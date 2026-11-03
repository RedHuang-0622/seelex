package integration

import (
	"context"
	"testing"
	"time"

	assembly "github.com/RedHuang-0622/seelex/application/assembly"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/protocol"
)

// switchDuringInFlightChat 在引擎回合仍在执行（未 release）时切换视图到另
// 一个空闲会话，测量切换是否等待引擎。引擎忙窗口同时覆盖“工具调用中/LLM
// 输出中”两类真实场景（工具/流的具体顺序语义由
// TestToolOrderingStableAfterSwitchToRunningSession、
// TestDeltasKeepFlowingAfterSwitchToRunningSession 另行覆盖）。
func switchDuringInFlightChat(t *testing.T, label string) {
	t.Helper()
	engine := newMultiSessionEngine()
	sessions := &liveCatalogSessions{}
	service := newLegacyTestService(t, engine, withTestSessions(sessions))
	defer service.components.lifecycleApplication.Shutdown()

	if err := service.components.submission.Submit(context.Background(), "task in flight"); err != nil {
		t.Fatal(err)
	}
	aID := engine.SessionID()
	waitChatStarted(t, engine.started[aID])

	engine.register("sess-b")
	sessions.setInfos([]model.SessionInfo{{ID: aID}, {ID: "sess-b"}})

	start := time.Now()
	if err := service.components.sessionResume.Resume("sess-b"); err != nil {
		t.Fatalf("[%s] switch while in-flight: %v", label, err)
	}
	switchCost := time.Since(start)
	if switchCost > 2*time.Second {
		t.Fatalf("[%s] switch took %s while engine in-flight（疑似等待引擎锁）", label, switchCost)
	}
	if got := viewSnapshot(t, service.components.frontendSnapshot).Session.ID; got != "sess-b" {
		t.Fatalf("[%s] active session after switch = %q, want sess-b", label, got)
	}
	// 原会话仍驻留且运行中（未被切换打断）。
	if !engine.HasSession(aID) {
		t.Fatalf("[%s] source session engine lost after switch", label)
	}
	close(engine.release[aID])
	if err := service.components.lifecycleApplication.WaitForIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Logf("[%s] switch while in-flight cost %s（引擎回合未被打断）", label, switchCost)
}

// TestSwitchDuringToolInvocation 复现：工具调用（引擎忙）期间切换会话。
func TestSwitchDuringToolInvocation(t *testing.T) {
	switchDuringInFlightChat(t, "tool-invocation")
}

// TestSwitchDuringLLMStreaming 复现：LLM 输出（引擎忙）期间切换会话。
func TestSwitchDuringLLMStreaming(t *testing.T) {
	switchDuringInFlightChat(t, "llm-streaming")
}

// TestSwitchDuringColdLoadSerializes 度量「冷加载占不占视图过渡 key」这条契约。
//
// 旧实现：整段冷加载（磁盘三读 / wire 装配 / 引擎恢复 / 队列回填）都在视图过渡
// key 内跑，于是 A 冷加载期间切到 B 会一直等到 A 完成——本用例当时把这段等待
// 记成瓶颈证据（用户现场：「一个会话激发冷加载，另一个会话就容易断掉」）。
//
// 现契约（2026-09-29 修复后）：冷加载先激活目标空壳、随即让出视图 key，装载在键
// 之外完成、按 epoch 判定发布。因此这里断言**切到 B 不再等 A**；同时仍要求 A 释放
// 装载后自身收口（不挂起、不互相干扰）。防死锁的那半句断言保留。
func TestSwitchDuringColdLoadSerializes(t *testing.T) {
	engine := newMultiSessionEngine()
	now := time.Now()
	gated := &gatedHistorySessions{
		scopedSessions: &scopedSessions{
			catalog: map[string][]model.SessionInfo{
				"": {
					{ID: "sess-cold", UpdatedAt: now},
					{ID: "sess-b", UpdatedAt: now},
				},
			},
			histories: map[string]map[string][]contract.EngineMessage{
				"": {
					"sess-cold": {{Role: "user", Content: "cold content"}},
					"sess-b":    {{Role: "user", Content: "b content"}},
				},
			},
		},
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	service := newLegacyTestService(t, engine, withTestSessions(gated))
	defer service.components.lifecycleApplication.Shutdown()
	t.Cleanup(gated.releaseNow)

	engine.register("sess-b")
	if err := service.components.sessionResume.Resume("sess-b"); err != nil {
		t.Fatalf("initial resume b: %v", err)
	}
	// 先让目录 worker 完成首轮枚举（其标题回退也会走历史读，避免与冷加载
	// 门闩混淆）。
	settleCtx, cancelSettle := context.WithTimeout(context.Background(), 5*time.Second)
	err := service.components.sessionQuery.WaitCatalogRefresh(settleCtx)
	cancelSettle()
	if err != nil {
		t.Fatalf("catalog settle: %v", err)
	}
	gated.armMu.Lock()
	gated.armed = true
	gated.armMu.Unlock()

	coldDone := make(chan error, 1)
	go func() {
		coldDone <- service.components.sessionResume.Resume("sess-cold")
	}()
	select {
	case <-gated.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("cold load never entered history read")
	}

	switchDone := make(chan error, 1)
	go func() {
		switchDone <- service.components.sessionResume.Resume("sess-b")
	}()
	// 预期：切到 B **不等** A 的冷加载（装载不再占视图过渡 key）。旧实现这里
	// 必然超时（B 排队等 A），正是用户现场的「另一个会话没反应」。
	switchCtx, cancelSwitch := context.WithTimeout(context.Background(), 2*time.Second)
	switched := false
	select {
	case err := <-switchDone:
		cancelSwitch()
		switched = true
		if err != nil {
			t.Fatalf("switch to b during cold load: %v", err)
		}
	case <-switchCtx.Done():
		cancelSwitch()
		t.Fatal("switch to b blocked on cold load（视图过渡 key 仍被整段装载占着）")
	}
	gated.releaseNow()

	select {
	case err := <-coldDone:
		if err != nil {
			t.Fatalf("cold resume: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cold resume deadlocked after release")
	}
	if !switched {
		select {
		case err := <-switchDone:
			if err != nil {
				t.Fatalf("switch to b after cold load: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("switch to b deadlocked after cold load released")
		}
	}
	t.Log("cold-load switch: b 不再等待 a 的冷加载（视图 key 不覆盖装载），且 a 释放后正常收口")
}

// TestBeginNewSessionSingleDraftOwner 复现/钉住“新建会话”的幂等与责任链：
// 存在当前草稿时重复 BeginNewSession 不产生新 ID；列表里同时出现多个草稿
// 行时只展示当前草稿（旧草稿隐藏、不删除数据）。
func TestBeginNewSessionSingleDraftOwner(t *testing.T) {
	now := time.Now()
	sessions := &scopedSessions{
		catalog:   map[string][]model.SessionInfo{"": nil},
		histories: map[string]map[string][]contract.EngineMessage{"": {}},
	}
	service := newLegacyTestService(t, &fakeEngine{}, withTestSessions(sessions))
	defer service.components.lifecycleApplication.Shutdown()

	// 草稿槽位与早分配 SID 归 DraftEntry owner：测试只读视图结果。
	if err := service.components.sessionDrafts.entry.Begin(); err != nil {
		t.Fatal(err)
	}
	first := viewSnapshot(t, service.components.frontendSnapshot).Session.ID
	if first == "" {
		t.Fatal("draft must hold a pre-assigned session ID")
	}
	// 目录里同时出现陈旧草稿与当前草稿：只展示当前草稿。
	sessions.mu.Lock()
	sessions.catalog[""] = []model.SessionInfo{
		{ID: "draft-old", Status: assembly.SessionStatusDraft, UpdatedAt: now.Add(-time.Hour)},
		{ID: first, Status: assembly.SessionStatusDraft, UpdatedAt: now},
	}
	sessions.histories[""]["draft-old"] = nil
	sessions.histories[""][first] = nil
	sessions.mu.Unlock()

	if err := service.components.sessionDrafts.entry.Begin(); err != nil {
		t.Fatal(err)
	}
	if got := viewSnapshot(t, service.components.frontendSnapshot).Session.ID; got != first {
		t.Fatalf("BeginNewSession changed draft owner: before=%q after=%q", first, got)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := service.components.sessionQuery.WaitCatalogRefresh(ctx); err != nil {
		t.Fatalf("catalog settle: %v", err)
	}
	snapshot := viewSnapshot(t, service.components.frontendSnapshot)
	rows := sessionIDsOf(snapshot.Sessions)
	if containsSessionID(rows, "draft-old") {
		t.Fatalf("stale draft visible in list: %v", rows)
	}
	if !containsSessionID(rows, first) {
		t.Fatalf("current draft missing from list: %v", rows)
	}
	listed := service.components.sessionQuery.ListSessions()
	if containsSessionID(sessionIDsOf(listed), "draft-old") {
		t.Fatalf("stale draft visible in ListSessions: %v", listed)
	}
}
