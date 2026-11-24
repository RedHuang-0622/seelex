package integration

import (
	"context"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
	session_runtime "github.com/RedHuang-0622/seelex/kernel/session"
	// 复用 prefix probe 的生产装配 harness（context_probe_harness_test.go，
	// 同包）：真实 assembler、真实 view 投影、fake 引擎驱动完整回合。
)

// TestContextUsageViewAfterTurn：回合结束后快照 runtime.context_usage 必须在
// （M1 红测口径「前端拿不到分段」的验收面），且预算各线与分段形状符合契约：
// 分段顺序固定（system → compacted → tool_schema → history → current_input，
// board 读面未装配时缺席）、预算各线取自装配同一份 ContextBudget、统计口径
// 是会话粒度（其它会话查询为 nil）。
//
// 最小运行：
//
//	go test ./application/assembly/integration -run TestContextUsageViewAfterTurn -v -count=1
func TestContextUsageViewAfterTurn(t *testing.T) {
	harness := newPrefixProbeHarness(t, 1_000_000)
	harness.startStream()

	harness.beginTurn("用量读面验收：说明当前上下文构成。")
	harness.streamText("好的，我先梳理当前上下文的分段构成。")
	harness.llmIteration("好的，我先梳理当前上下文的分段构成。", "整理分段。", nil)
	harness.finishTurn("好的，我先梳理当前上下文的分段构成。")

	view := harness.service.components.view.
		CollectRuntimeProjectionFor(context.Background(), harness.session).Runtime.ContextUsage
	if view == nil {
		t.Fatal("回合结束后 runtime.context_usage 缺席：viewstate 投影或装配接线断了")
	}
	if !view.Available {
		t.Fatalf("Available = false，want true: %+v", view)
	}
	if view.Window <= 0 || view.Budget <= 0 || view.HardLine <= 0 || view.TargetLine <= 0 || view.SafetyGap <= 0 {
		t.Fatalf("预算各线必须取自装配同一份 ContextBudget（全为正）: %+v", view)
	}
	if view.HardLine > view.Window || view.Budget > view.Window {
		t.Fatalf("预算各线超出窗口（判据/报表分叉嫌疑）: window=%d budget=%d hard=%d",
			view.Window, view.Budget, view.HardLine)
	}
	if view.Estimated <= 0 {
		t.Fatalf("Estimated 必须是装配当轮估算: %+v", view)
	}
	wantOrder := []string{"system", "compacted", "tool_schema", "history", "current_input"}
	if len(view.Zones) < len(wantOrder) {
		t.Fatalf("分段数 = %d，want ≥ %d（核心五段固定形状）: %+v", len(view.Zones), len(wantOrder), view.Zones)
	}
	for index, kind := range wantOrder {
		if view.Zones[index].Kind != kind {
			t.Fatalf("分段 %d kind = %s，want %s（顺序是契约，前端不重排）: %+v",
				index, view.Zones[index].Kind, kind, view.Zones)
		}
		if !view.Zones[index].Injected {
			t.Fatalf("核心分段 %s 必须是已注入: %+v", kind, view.Zones[index])
		}
	}
	if view.Zones[2].Tokens <= 0 {
		t.Fatalf("tool_schema 段必须为正（harness 装配了可见工具）: %+v", view.Zones[2])
	}
	for _, zone := range view.Zones[len(wantOrder):] {
		if zone.Kind != "board" {
			t.Fatalf("核心五段之后只允许 board 段，出现 %q: %+v", zone.Kind, zone)
		}
		if zone.Injected {
			t.Fatalf("board 粗估段未注入时 Injected 必须为 false（不计占用）: %+v", zone)
		}
	}
	// 会话粒度裁决：其它会话不携带本会话的用量视图。
	if other := harness.service.components.view.
		CollectRuntimeProjectionFor(context.Background(), "s-other-session").Runtime.ContextUsage; other != nil {
		t.Fatalf("会话粒度被破坏：其它会话拿到读数 %+v", other)
	}
}

// TestContextUsageViewOnColdAndWarmResume verifies that resuming a persisted
// session (cold resume into a fresh Service, and subsequent warm resume)
// computes and projects runtime.context_usage immediately without waiting for
// a new turn.
func TestContextUsageViewOnColdAndWarmResume(t *testing.T) {
	history := []contract.EngineMessage{
		{Role: "user", Content: "hello resume usage"},
		{Role: "assistant", Content: "here is the persisted answer"},
	}
	engine := &fakeEngine{sessionID: "session-usage-resume", history: history}
	sessions := &contextAwareSessions{archiveSessions: archiveSessions{history: history}}
	first := newLegacyTestService(t, engine, withTestSessions(sessions), withTestRuntime(runtimeWithContextLimits{
		fakeRuntime: &fakeRuntime{}, window: 1_000_000, output: 8192,
	}))
	first.ViewMu.Lock()
	first.Core.Snapshot.Session = model.SessionState{ID: "session-usage-resume", Name: "Usage Resume"}
	first.Core.Snapshot.Conversation = []model.Message{
		{ID: "u1", Role: "user", Content: "hello resume usage", CreatedAt: time.Now()},
		{ID: "a1", Role: "assistant", Content: "here is the persisted answer", CreatedAt: time.Now()},
	}
	first.components.sessions.SetSessionTitleLocked("session-usage-resume", model.SessionTitle{Value: "Usage Resume", Source: "first_request"})
	first.ViewMu.Unlock()
	if err := first.components.sessions.PersistCurrentSession(session_runtime.Location{Meta: model.SessionInfo{ID: "session-usage-resume"}}, "session-usage-resume"); err != nil {
		t.Fatalf("PersistCurrentSession: %v", err)
	}

	// Cold resume in a brand-new Service (lastUsage map is empty).
	restored := newLegacyTestService(t, &fakeEngine{}, withTestSessions(sessions), withTestRuntime(runtimeWithContextLimits{
		fakeRuntime: &fakeRuntime{}, window: 1_000_000, output: 8192,
	}))
	if err := restored.components.sessionResume.Resume("session-usage-resume"); err != nil {
		t.Fatalf("cold Resume: %v", err)
	}
	coldSnap := viewSnapshot(t, restored.components.frontendSnapshot)
	if coldSnap.Runtime.ContextUsage == nil {
		t.Fatal("cold Resume: runtime.context_usage is nil, want populated usage view")
	}
	usage := coldSnap.Runtime.ContextUsage
	if !usage.Available || usage.Window <= 0 || usage.Budget <= 0 || usage.HardLine <= 0 || usage.Estimated <= 0 {
		t.Fatalf("cold Resume: invalid context_usage = %+v", usage)
	}
	if len(usage.Zones) < 5 || usage.Zones[0].Kind != "system" || usage.Zones[2].Kind != "tool_schema" || usage.Zones[3].Kind != "history" {
		t.Fatalf("cold Resume: unexpected zones = %+v", usage.Zones)
	}
	if usage.Zones[2].Tokens <= 0 || usage.Zones[3].Tokens <= 0 {
		t.Fatalf("cold Resume: expected positive tool_schema and history tokens, got %+v", usage.Zones)
	}

	// Switch away and warm-resume back without running any turn in `restored`.
	if err := restored.components.sessionDrafts.entry.Begin(); err != nil {
		t.Fatalf("Begin draft: %v", err)
	}
	if err := restored.components.sessionResume.Resume("session-usage-resume"); err != nil {
		t.Fatalf("warm Resume: %v", err)
	}
	warmSnap := viewSnapshot(t, restored.components.frontendSnapshot)
	if warmSnap.Runtime.ContextUsage == nil {
		t.Fatal("warm Resume: runtime.context_usage is nil, want populated usage view")
	}
}
