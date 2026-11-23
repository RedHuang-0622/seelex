//go:build gui

package entry

// split_frontend_gui_test.go —— gui 产物里 split 放行面与关键端口分级（D7）。
//
// 原件在 boot 包（split_frontend_gui_test.go 的判据 1 与判据 2 前一半），随 M1
// （docs/2026-11-10-gui-slimming/plan.md）随被测符号迁入 entry：它们测的是
// `splitWiredFrontends` / `splitGUIDependencies`（entry 未导出符号），留在 boot
// 在 gui 标签下本来就编译不过（未导出符号跨包不可见）。真板真宿主的 rig 判据
// 仍留在 boot（依赖 startTestHub / RunHost 测试现场，走导出面 SplitAttachGUI）。

import (
	"context"
	"strings"
	"testing"
	"time"

	. "github.com/RedHuang-0622/seelex/boot/frontendapp"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// —— 判据 1：放行面只有 gui ——

func TestSplitGUIProductWiresReferenceFrontends(t *testing.T) {
	if len(splitWiredFrontends) != 1 || splitWiredFrontends[0] != "gui" {
		t.Fatalf("gui 产物里 split 放行的形态 = %v，期望只有 gui（决议 2026-11-10：每个前端产物只含自己）",
			splitWiredFrontends)
	}
	if !splitFrontendWired("gui") {
		t.Fatalf("splitFrontendWired(\"gui\") = false：gui 已迁到驱动面")
	}
	for _, frontend := range []string{"tui", "headless", "backend", "console", ""} {
		if splitFrontendWired(frontend) {
			t.Fatalf("%q 被放行了：决议后 gui 产物只装 GUI，其余形态一律拒绝", frontend)
		}
	}

	// backend 仍然是"尚未迁到驱动面"那句：说清缺什么 + 如实说明（mono 产物退役
	// 2026-11-21 后没有 -topology=mono 逃生口）。
	for _, frontend := range []string{"backend"} {
		message := splitFrontendNotWired(frontend).Error()
		for _, want := range []string{frontend, "缺", "owner", "mono 产物已退役"} {
			if !strings.Contains(message, want) {
				t.Fatalf("%s 的拒绝文案里没有 %q（D7：要说清缺什么 + 下一步）：%v", frontend, want, message)
			}
		}
	}

	// tui 在 gui 产物里的说法是"这个二进制没有 TUI"，不是"没迁到驱动面"。
	tuiMessage := errSplitTUIUnavailable().Error()
	if !strings.Contains(tuiMessage, "未包含 TUI") {
		t.Fatalf("gui 产物对 tui 的说法不对（应说清本产物没有 TUI）：%v", tuiMessage)
	}
	if strings.Contains(tuiMessage, "尚未迁到驱动面") {
		t.Fatalf("TUI 早已迁到驱动面，这句话在这里是错的：%v", tuiMessage)
	}

	// headless 同理（决议 2026-11-10：headless 由独立产物承担；mono 产物退役
	// 2026-11-21 后发布链已无对应产物）。
	headlessMessage := errSplitHeadlessUnavailable().Error()
	if !strings.Contains(headlessMessage, "未包含 headless") {
		t.Fatalf("gui 产物对 headless 的说法不对（应说清本产物没有 headless）：%v", headlessMessage)
	}
	if strings.Contains(headlessMessage, "尚未迁到驱动面") {
		t.Fatalf("headless 早已迁到驱动面，这句话在这里是错的：%v", headlessMessage)
	}
}

// —— 判据 2 的前一半：关键端口缺失必须拒绝启动（D7）——

func TestSplitGUIDependenciesRefusesMissingCriticalPorts(t *testing.T) {
	if _, _, err := splitGUIDependencies(DriverPorts{}, splitGUIDriverID, nil); err == nil {
		t.Fatalf("空 DriverPorts 也装配成功：关键缺失会被静默降级成「看起来跑起来了」")
	} else {
		message := err.Error()
		for _, want := range []string{"catalog", "reads", "turns", "answers", "observations", "boot/residency.go"} {
			if !strings.Contains(message, want) {
				t.Fatalf("关键缺失的文案里没有 %q（要点名缺哪一格 + 下一步）：%v", want, message)
			}
		}
	}

	// 边缘格缺失**不许静默**，但也不许拒绝启动：五格关键给足、四格边缘留空。
	var reports []string
	deps, view, err := splitGUIDependencies(splitTestCriticalPorts(), splitGUIDriverID, func(message string) {
		reports = append(reports, message)
	})
	if err != nil {
		t.Fatalf("只有边缘格缺失却拒绝启动（那是把边缘当关键）：%v", err)
	}
	if deps.SessionCatalog == nil || deps.ViewSnapshot == nil || deps.SessionSubmit == nil {
		t.Fatalf("装配器交回的关键格是 nil：%+v", deps)
	}
	if view == nil {
		t.Fatalf("装配器没有交出驱动侧视图状态（选中会话/翻页窗口要靠它）")
	}
	// 边缘格逐格上报（端口面持续生长，数量不钉死；这四个是最早登记的边缘格，
	// 它们缺席必须仍在降级文案里点名）。
	if len(reports) < 4 {
		t.Fatalf("边缘格缺失只上报了 %d 条，至少应覆盖 lifecycle / orphans / residency / subagents：%v",
			len(reports), reports)
	}
	for _, want := range []string{"lifecycle", "orphans", "residency", "subagents"} {
		if !strings.Contains(strings.Join(reports, "\n"), want) {
			t.Fatalf("边缘格 %q 缺席降级文案（D7：边缘缺失必须说出原因）：%v", want, reports)
		}
	}
}

// —— 判据 2 前一半用的假端口（只给关键五格，边缘四格故意留空）——

type splitTestCatalog struct{ sessions []port.SessionSummary }

func (c splitTestCatalog) ListSessions(context.Context) ([]port.SessionSummary, error) {
	return c.sessions, nil
}

type splitTestReads struct{}

func (splitTestReads) Snapshot(context.Context, string, int) (port.Snapshot, error) {
	return port.Snapshot{}, nil
}

func (splitTestReads) History(context.Context, string, uint64, int) (port.HistoryPage, error) {
	return port.HistoryPage{}, nil
}

type splitTestTurns struct{}

func (splitTestTurns) StartTurn(context.Context, port.TurnRequest) (port.TurnReceipt, error) {
	return port.TurnReceipt{Accepted: true}, nil
}

func (splitTestTurns) StopTurn(context.Context, port.StopRequest) (port.StopReceipt, error) {
	return port.StopReceipt{Accepted: true}, nil
}

type splitTestAnswers struct{}

func (splitTestAnswers) AnswerInteraction(context.Context, port.AnswerRequest) (port.AnswerReceipt, error) {
	return port.AnswerReceipt{Accepted: true}, nil
}

type splitTestObservations struct{}

func (splitTestObservations) Observe(context.Context, port.ObservationOptions) (<-chan port.Push, error) {
	return make(chan port.Push), nil
}

func (splitTestObservations) Ack(context.Context, map[string]uint64) error { return nil }

// splitTestCriticalPorts 只交关键五格：边缘四格缺失时必须"上报但不拒绝"。
func splitTestCriticalPorts() DriverPorts {
	return DriverPorts{
		Catalog: splitTestCatalog{sessions: []port.SessionSummary{{
			SessionID: "sess-fake", Title: "假会话", UpdatedAt: time.Now().UTC(),
		}}},
		Reads:        splitTestReads{},
		Turns:        splitTestTurns{},
		Answers:      splitTestAnswers{},
		Observations: splitTestObservations{},
	}
}

// 编译期断言：假端口真的满足那些接口（写错一个方法名就该在这里红，而不是在装配期）。
var (
	_ port.Catalog      = splitTestCatalog{}
	_ port.Reads        = splitTestReads{}
	_ port.Turns        = splitTestTurns{}
	_ port.Answers      = splitTestAnswers{}
	_ port.Observations = splitTestObservations{}
)
