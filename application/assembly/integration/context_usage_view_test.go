package integration

import (
	"context"
	"testing"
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
