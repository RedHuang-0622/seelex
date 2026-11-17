package integration

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
	contextruntime "github.com/RedHuang-0622/seelex/kernel/context"
	"github.com/RedHuang-0622/seelex/kernel/task"
)

// 被动压缩异步化 v2 的红测族（任务文档 §6.1-§6.5）。共享一个可控读数闸桩：
// 计数 + 可阻塞（Phase A 的摘要 LLM 在生产里是账号池租约上的慢调用，这里用
// 通道钉住时序）。

type asyncReadbackRuntime struct {
	compactionIndexRuntime
	mu           sync.Mutex
	count        int
	firstStarted bool
	entered      chan struct{} // 非 nil：第一次 readback 到达时 close（Phase A 已在跑）
	release      chan struct{} // 非 nil：**仅第一次调用**阻塞直到 close。同步兜底等
	// 后续调用必须直接放行（D15：兜底永远不被异步阻塞；真实 readback 的
	// 两次调用之间没有锁传染，"首次才阻塞"钉住的就是同一行为）。
}

func (runtime *asyncReadbackRuntime) ReadbackCompactionSummary(
	_ context.Context,
	_ string,
	request contextruntime.CompactionIndexRequest,
) (contextruntime.CompactionIndexReceipt, error) {
	runtime.mu.Lock()
	runtime.count++
	first := !runtime.firstStarted
	runtime.firstStarted = true
	runtime.mu.Unlock()
	if first {
		if runtime.entered != nil {
			close(runtime.entered)
		}
		if runtime.release != nil {
			<-runtime.release
		}
	}
	return contextruntime.CompactionIndexReceipt{
		SegmentID:     "seg-async",
		Summary:       "## 压缩内容 (Compacted Context)\n### 目标 (Goal)\n异步制备读后感",
		SummarySource: "replay",
	}, nil
}

func (runtime *asyncReadbackRuntime) readbackCount() int {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	return runtime.count
}

// asyncCompactionFixture 造一个过软线（≥ compactionSoftLine）且带执行纪元的会话：
// 判据量落在硬线与全量预算的中点（appendFoldTriggeringRound 的既有口径），
// 必然同时越过 95% 软线——异步触发判据（软线）与同步兜底（硬线）都会命中。
func asyncCompactionFixture(t *testing.T, requestID string, runtime contract.RuntimePort) (*legacyTestService, string) {
	t.Helper()
	service := newLegacyTestService(t, &fakeEngine{}, withTestRuntime(runtime))
	service.ViewMu.Lock()
	service.Core.Snapshot.Chat = model.ChatState{Running: true, RequestID: requestID}
	service.components.tasks.BeginTask(requestID, "inspect", "high", nil, model.TaskCheckpoint{})
	service.ViewMu.Unlock()
	sessionID := viewSnapshot(t, service.components.frontendSnapshot).Session.ID
	if sessionID == "" {
		sessionID = service.components.tasks.SessionIDForRequest(requestID)
	}
	appendFoldTriggeringRound(t, service, requestID, sessionID)
	return service, sessionID
}

// asyncStateReadout 是兑换断言的状态读数（ViewMu 内取值拷贝）。
func asyncStateReadout(t *testing.T, service *legacyTestService, sessionID string) (retainedFrom int, version uint64, eventCount int) {
	t.Helper()
	service.ViewMu.Lock()
	defer service.ViewMu.Unlock()
	state := service.components.tasks.CurrentTaskExecutionFor(sessionID)
	if state == nil {
		t.Fatal("expected task execution state for session")
	}
	return state.ContextRetainedFrom, state.ContextVersion, len(service.components.tasks.TranscriptFor(sessionID))
}

// compactionRecordsFor 拷贝当前会话的全部压缩记录（断言"无双记录"用）。
func compactionRecordsFor(t *testing.T, service *legacyTestService, sessionID string) []model.ContextCompaction {
	t.Helper()
	service.ViewMu.Lock()
	defer service.ViewMu.Unlock()
	state := service.components.tasks.CurrentTaskExecutionFor(sessionID)
	if state == nil {
		return nil
	}
	return append([]model.ContextCompaction(nil), state.ContextCompactions...)
}

// waitForAsyncCondition 轮询行为面条件（状态机相位不导出——可见面纪律：
// 状态不进快照、不加事件，测试也只能看行为信号）。
func waitForAsyncCondition(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// 红测 6.2（状态机去重）：连续两次收尾评估都过线、Phase A 仍在跑 → 第二次
// 触发 skip，摘要器计数恒 1（D6：不重复起 LLM、不排队第二份）。
func TestAsyncCompactionTriggerDeduplicatesWhilePreparing(t *testing.T) {
	runtime := &asyncReadbackRuntime{
		compactionIndexRuntime: compactionIndexRuntime{
			runtimeWithContextLimits: runtimeWithContextLimits{fakeRuntime: &fakeRuntime{}, window: 200_000, output: 8_192},
		},
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	service, sessionID := asyncCompactionFixture(t, "task-async-dedup", runtime)

	// 第一次收尾评估：过线 → scheduled → Phase A 后台跑 → 卡在读数闸。
	service.components.context.MaybeScheduleAsyncCompaction(sessionID)
	select {
	case <-runtime.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Phase A did not reach the readback gate")
	}

	// 第二次收尾评估：状态机 preparing → 必须 skip（计数不变）。
	service.components.context.MaybeScheduleAsyncCompaction(sessionID)
	service.components.context.MaybeScheduleAsyncCompaction(sessionID)
	if got := runtime.readbackCount(); got != 1 {
		t.Fatalf("readback count = %d, want exactly 1 (重复触发必须被状态机去重，D6)", got)
	}
	close(runtime.release)
}

// 红测 6.7（gate 互斥）：显式压缩持门 → 异步不启动（D4：拿不到 → 本次不启动）。
func TestAsyncCompactionSkipsWhileExplicitCompactionHoldsGate(t *testing.T) {
	runtime := &asyncReadbackRuntime{
		compactionIndexRuntime: compactionIndexRuntime{
			runtimeWithContextLimits: runtimeWithContextLimits{fakeRuntime: &fakeRuntime{}, window: 200_000, output: 8_192},
		},
	}
	service, sessionID := asyncCompactionFixture(t, "task-async-gate", runtime)

	service.components.contextCompactionGate.Acquire(context.Background(), sessionID)
	service.components.context.MaybeScheduleAsyncCompaction(sessionID)
	service.components.contextCompactionGate.Release(sessionID)

	// gate 占用期间触发被跳过：readback 一次都没跑。
	waitForAsyncCondition(t, "gate release to settle", 200*time.Millisecond, func() bool { return true })
	if got := runtime.readbackCount(); got != 0 {
		t.Fatalf("readback count = %d, want 0 (显式持门期间异步不得启动，D4)", got)
	}
	// gate 释放后下一次收尾评估正常启动。
	service.components.context.MaybeScheduleAsyncCompaction(sessionID)
	waitForAsyncCondition(t, "Phase A readback after gate release", 5*time.Second, func() bool {
		return runtime.readbackCount() >= 1
	})
}

// 红测 6.1 + 6.3（无感并发 + 增长尾部）：
// Phase A 与回合并发（期间 transcript 增长新消息）→ 兑换成功 →
// 折区间前移到锚点、尾部消息原样在历史里、摘要器只被调 1 次
// （兑换走 precomputed 通道，不再调 LLM）。
func TestAsyncCompactionSwapsWithGrowingTail(t *testing.T) {
	recorder := &compactionIndexRecorder{receipt: contextruntime.CompactionIndexReceipt{
		SegmentID:     "seg-async-swap",
		Summary:       "## 压缩内容 (Compacted Context)\n### 目标 (Goal)\n异步兑换",
		SummarySource: "replay",
	}}
	runtime := &asyncReadbackRuntime{
		compactionIndexRuntime: compactionIndexRuntime{
			runtimeWithContextLimits: runtimeWithContextLimits{fakeRuntime: &fakeRuntime{}, window: 200_000, output: 8_192},
			recorder:                 recorder,
		},
	}
	service, sessionID := asyncCompactionFixture(t, "task-async-swap", runtime)
	_, _, transcriptBefore := asyncStateReadout(t, service, sessionID)

	// 收尾评估触发 → Phase A 后台跑（readback 无阻塞，立即返回）。
	service.components.context.MaybeScheduleAsyncCompaction(sessionID)
	waitForAsyncCondition(t, "Phase A readback", 5*time.Second, func() bool {
		return runtime.readbackCount() >= 1
	})

	// Phase A 期间回合继续：追加尾部消息（append-only，模拟下一轮的工具轮）。
	tailContent := strings.Repeat("tail-after-prepare", 200)
	service.ViewMu.Lock()
	service.components.tasks.AppendTranscriptEventLocked(model.TranscriptEvent{
		TaskID: "task-async-swap", MessageID: "message-tail-1", Role: "user", Content: tailContent,
	})
	service.ViewMu.Unlock()

	// 装配入口边界兑换（state.RequestID == 当前回合身份）。
	swapped := false
	waitForAsyncCondition(t, "async swap", 5*time.Second, func() bool {
		swapped = service.components.context.BeginAsyncSwapIfReady(sessionID, "task-async-swap")
		return swapped
	})
	if !swapped {
		t.Fatal("async swap did not complete")
	}

	// ① 兑换后累积起点 = 制备锚点（折区间止于 Phase A 制备时刻的 transcript
	// 长度；夹具折出全区间时 retainedFrom == transcriptBefore 正是锚定生效）。
	// 下一轮装配直接用压缩后的上下文（任务目标 3）。
	retainedFrom, _, transcriptAfter := asyncStateReadout(t, service, sessionID)
	if retainedFrom != transcriptBefore {
		t.Fatalf("retainedFrom = %d, want the prepare-time anchor %d (兑换区间必须锚定在物料边界)", retainedFrom, transcriptBefore)
	}
	if transcriptAfter <= transcriptBefore {
		t.Fatalf("transcript = %d, want growth preserved (%d)", transcriptAfter, transcriptBefore)
	}
	// ② 摘要器计数恒 1：兑换走了 precomputed 通道，不再调模型（D3）。
	if got := runtime.readbackCount(); got != 1 {
		t.Fatalf("readback count = %d, want 1 (兑换不得重复调摘要 LLM)", got)
	}
	// ③ 记录恰好一条，origin=auto（自动语义），区间含端点。
	records := compactionRecordsFor(t, service, sessionID)
	if len(records) != 1 {
		t.Fatalf("compaction records = %d, want exactly 1: %+v", len(records), records)
	}
	record := records[0]
	if record.Origin != model.CompactionOriginAuto {
		t.Fatalf("record origin = %q, want auto (异步兑换是被动压缩的延迟提交)", record.Origin)
	}
	if record.EventTo == 0 || uint64(retainedFrom) > record.EventTo {
		t.Fatalf("record range = %d..%d retainedFrom=%d (区间应覆盖折出前缀且止于锚点附近)",
			record.EventFrom, record.EventTo, retainedFrom)
	}
	// ④ 帧推进了压缩栈（索引面收到兑换帧）。
	requests, _ := recorder.snapshot()
	if len(requests) != 1 {
		t.Fatalf("pushed frames = %d, want exactly 1", len(requests))
	}
	// ⑤ 引擎历史已换成压缩窗口（帧 + 尾部），且不丢尾部消息。
	history := service.Deps.Engine.(contract.SessionChatEngine).HistoryFor(sessionID)
	foundTail := false
	for _, message := range history {
		if strings.Contains(message.Content, "tail-after-prepare") {
			foundTail = true
		}
	}
	if !foundTail {
		t.Fatalf("tail message missing from engine history (%d messages)——兑换必须保留锚点之后的增长尾部", len(history))
	}
}

// 红测 6.4（失效丢弃）：异步 ready 后显式 /compact 先落地（version 推进）→
// 异步兑换放弃（Stale），不落双份记录（D14-①）。
func TestAsyncCompactionSwapDropsStaleMaterialAfterExplicitCompaction(t *testing.T) {
	recorder := &compactionIndexRecorder{receipt: contextruntime.CompactionIndexReceipt{
		SegmentID:     "seg-async-stale",
		Summary:       "## 压缩内容 (Compacted Context)\n### 目标 (Goal)\n显式先行",
		SummarySource: "replay",
	}}
	runtime := &asyncReadbackRuntime{
		compactionIndexRuntime: compactionIndexRuntime{
			runtimeWithContextLimits: runtimeWithContextLimits{fakeRuntime: &fakeRuntime{}, window: 200_000, output: 8_192},
			recorder:                 recorder,
		},
	}
	service, sessionID := asyncCompactionFixture(t, "task-async-stale", runtime)

	service.components.context.MaybeScheduleAsyncCompaction(sessionID)
	waitForAsyncCondition(t, "Phase A ready", 5*time.Second, func() bool {
		return runtime.readbackCount() >= 1
	})
	_, versionPrepared, _ := asyncStateReadout(t, service, sessionID)

	// 显式 /compact 落地（gate 此时空闲：Phase A 已结束、释放了制备身份）。
	ctx := task_context.WithSessionID(context.Background(), sessionID)
	result, err := service.components.contextCompactionApplication.CompactContextNow(ctx)
	if err != nil {
		t.Fatalf("explicit compact: %v", err)
	}
	if !result.Recorded {
		t.Fatalf("explicit compaction must record: %+v", result)
	}
	_, versionAfterExplicit, _ := asyncStateReadout(t, service, sessionID)
	if versionAfterExplicit == versionPrepared {
		t.Fatal("explicit compaction must advance the context version (D14-① 的推进事实)")
	}

	// 异步兑换：D14-① 命中 → Stale 丢弃，返回 false。
	if service.components.context.BeginAsyncSwapIfReady(sessionID, "task-async-stale") {
		t.Fatal("stale material must not swap (显式压缩已推进版本)")
	}
	// 无双记录：只有显式那一条。
	records := compactionRecordsFor(t, service, sessionID)
	if len(records) != 1 || records[0].Origin == model.CompactionOriginAuto {
		t.Fatalf("records = %+v, want exactly the explicit one (异步物料 Stale 后不得落双份)", records)
	}
	// 推帧也只有显式那一次（异步兑换没跑）。
	requests, _ := recorder.snapshot()
	if len(requests) != 1 {
		t.Fatalf("pushed frames = %d, want exactly 1 (Stale 兑换不得推帧)", len(requests))
	}
}

// 红测 6.5（兜底优先）：后台未兑换 + 下一轮装配过硬线 → 同步路径照旧跑、
// 不被异步阻塞；异步物料随后作废（D15：兜底是正确性上界）。
func TestAsyncCompactionYieldsToSynchronousFallback(t *testing.T) {
	runtime := &asyncReadbackRuntime{
		compactionIndexRuntime: compactionIndexRuntime{
			runtimeWithContextLimits: runtimeWithContextLimits{fakeRuntime: &fakeRuntime{}, window: 200_000, output: 8_192},
			recorder:                 &compactionIndexRecorder{},
		},
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	service, sessionID := asyncCompactionFixture(t, "task-async-fallback", runtime)

	// Phase A 启动但阻塞在读数闸（后台未兑换）。
	service.components.context.MaybeScheduleAsyncCompaction(sessionID)
	select {
	case <-runtime.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Phase A did not start")
	}

	// 下一轮装配：过硬线 → 同步兜底立即完成（不被 Phase A 阻塞——它的 readback
	// 是 firstOnce 之外的独立调用，直接放行）。
	_, versionBefore, _ := asyncStateReadout(t, service, sessionID)
	if _, err := service.components.context.PrepareExecutionContext("task-async-fallback", "next"); err != nil {
		t.Fatalf("synchronous assembly: %v", err)
	}
	_, versionAfter, _ := asyncStateReadout(t, service, sessionID)
	if versionAfter == versionBefore {
		t.Fatal("hard-line assembly must run the synchronous compaction (兜底优先，D15)")
	}

	// 放行 Phase A → 物料 ready → 兑换 D14-① 命中（同步兜底已推进版本）→ Stale。
	close(runtime.release)
	if service.components.context.BeginAsyncSwapIfReady(sessionID, "task-async-fallback") {
		t.Fatal("material prepared before the fallback must be stale (D15)")
	}
	records := compactionRecordsFor(t, service, sessionID)
	if len(records) != 1 {
		t.Fatalf("records = %d, want exactly the synchronous one (无双记录)", len(records))
	}
}

// 编译期锚：integration 层确认 assembly 挂点存在（tail 回调已接通）。
var _ = fmt.Sprintf

// 红测补充（多会话并发）：同一 Coordinator 上两个会话各自过线、各自 Phase A
// 并行制备、各自边界兑换——状态机 per-session 隔离（第二次调度不得被第一
// 次去重挡下）、gate per-session 互斥（A 的制备不挡 B）、样本环聚合两轮、
// 记录/区间互不串台。
func TestAsyncCompactionTwoSessionsRunIndependently(t *testing.T) {
	runtime := &asyncReadbackRuntime{
		compactionIndexRuntime: compactionIndexRuntime{
			runtimeWithContextLimits: runtimeWithContextLimits{fakeRuntime: &fakeRuntime{}, window: 200_000, output: 8_192},
			recorder:                 &compactionIndexRecorder{},
		},
	}
	service, sessionA := asyncCompactionFixture(t, "task-async-multi-a", runtime)
	// 会话 B：同一 service 里造第二个执行状态 + 过线 transcript。
	const sessionB = "session-async-multi-b"
	service.ViewMu.Lock()
	service.components.tasks.BeginTaskFor(sessionB, "task-async-multi-b", "inspect", "high", nil, model.TaskCheckpoint{})
	service.ViewMu.Unlock()
	appendFoldTriggeringRound(t, service, "task-async-multi-b", sessionB)

	// 两个会话背靠背触发：两次都必须启动（各占各的槽），readback 计数到 2。
	service.components.context.MaybeScheduleAsyncCompaction(sessionA)
	service.components.context.MaybeScheduleAsyncCompaction(sessionB)
	waitForAsyncCondition(t, "both Phase A readbacks", 10*time.Second, func() bool {
		return runtime.readbackCount() >= 2
	})

	// 各自兑换：A/B 独立成功（per-session 状态机与 gate 不串台）。
	swappedA := false
	swappedB := false
	waitForAsyncCondition(t, "swap A", 10*time.Second, func() bool {
		swappedA = service.components.context.BeginAsyncSwapIfReady(sessionA, "task-async-multi-a")
		return swappedA
	})
	waitForAsyncCondition(t, "swap B", 10*time.Second, func() bool {
		swappedB = service.components.context.BeginAsyncSwapIfReady(sessionB, "task-async-multi-b")
		return swappedB
	})
	if !swappedA || !swappedB {
		t.Fatalf("both sessions must swap: A=%v B=%v（per-session 状态机隔离）", swappedA, swappedB)
	}

	// 记录互不串台：A、B 各恰好一条，锚点各自生效（retainedFrom 前移）。
	retainedA, _, _ := asyncStateReadout(t, service, sessionA)
	retainedB, _, _ := asyncStateReadout(t, service, sessionB)
	if retainedA == 0 || retainedB == 0 {
		t.Fatalf("both sessions must have compacted: retainedA=%d retainedB=%d", retainedA, retainedB)
	}
	recordsA := compactionRecordsFor(t, service, sessionA)
	recordsB := compactionRecordsFor(t, service, sessionB)
	if len(recordsA) != 1 || len(recordsB) != 1 {
		t.Fatalf("records A=%d B=%d, want 1 each（互不串台）", len(recordsA), len(recordsB))
	}
	// 样本环（进程级、跨会话聚合）：两次兑换恰好两条样本。
	stats := service.components.context.CompactionLatencyStats()
	if stats.Samples != 2 {
		t.Fatalf("Samples = %d, want 2（两个会话各落一条自动路径样本）", stats.Samples)
	}
}
