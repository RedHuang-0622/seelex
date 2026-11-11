//go:build !gui && !tui

package entry

// split_headless_test.go 钉住 headless 的 split 装配只吃统一端口。
//
// 标签随 split_headless.go 走 `!gui && !tui`（M1 标签矩阵；tui 产物不编译本文件，
// TUI 驱动装配的分级行为判据随被测函数留 `split_tui_dependencies_test.go`，
// 同 `tui` 标签）。原件在 boot 包，随 M1（docs/2026-11-10-gui-slimming/plan.md）
// 随被测函数 `splitHeadlessDependencies`（entry 未导出函数）迁入 entry。真进程链路判据
// （TestSplitHeadlessReachesTheSessiondRow）仍留在 boot：它依赖 boot 的
// startTestHub / RunHost 测试现场，且走的是导出面 `entry.SplitAttachHeadless`。

import (
	"context"
	"strings"
	"testing"

	. "github.com/RedHuang-0622/seelex/boot/frontendapp"
	"github.com/RedHuang-0622/seelex/driver/port"
)

type splitHeadlessCatalog struct{}

func (splitHeadlessCatalog) ListSessions(context.Context) ([]port.SessionSummary, error) {
	return []port.SessionSummary{{SessionID: "sess-headless", Title: "headless"}}, nil
}

type splitHeadlessReads struct{}

func (splitHeadlessReads) Snapshot(context.Context, string, int) (port.Snapshot, error) {
	return port.Snapshot{SessionID: "sess-headless"}, nil
}

func (splitHeadlessReads) History(context.Context, string, uint64, int) (port.HistoryPage, error) {
	return port.HistoryPage{}, nil
}

type splitHeadlessTurns struct{}

func (splitHeadlessTurns) StartTurn(context.Context, port.TurnRequest) (port.TurnReceipt, error) {
	return port.TurnReceipt{Accepted: true}, nil
}

func (splitHeadlessTurns) StopTurn(context.Context, port.StopRequest) (port.StopReceipt, error) {
	return port.StopReceipt{Accepted: true}, nil
}

type splitHeadlessAnswers struct{}

func (splitHeadlessAnswers) AnswerInteraction(context.Context, port.AnswerRequest) (port.AnswerReceipt, error) {
	return port.AnswerReceipt{Accepted: true}, nil
}

type splitHeadlessObservations struct{}

func (splitHeadlessObservations) Observe(context.Context, port.ObservationOptions) (<-chan port.Push, error) {
	return make(chan port.Push), nil
}

func (splitHeadlessObservations) Ack(context.Context, map[string]uint64) error { return nil }

func TestSplitHeadlessDependenciesUseUnifiedPorts(t *testing.T) {
	deps, view, err := splitHeadlessDependencies(DriverPorts{
		Catalog:      splitHeadlessCatalog{},
		Reads:        splitHeadlessReads{},
		Turns:        splitHeadlessTurns{},
		Answers:      splitHeadlessAnswers{},
		Observations: splitHeadlessObservations{},
	}, nil)
	if err != nil {
		t.Fatalf("关键端口齐全却装配失败：%v", err)
	}
	if deps.Snapshot == nil || deps.Submission == nil || deps.Catalog == nil || deps.Interaction == nil {
		t.Fatalf("split headless 的关键格不齐：%+v", deps)
	}
	if view == nil {
		t.Fatal("split headless 没有交出驱动侧视图状态")
	}
}

func TestSplitHeadlessRefusesMissingCriticalPorts(t *testing.T) {
	_, _, err := splitHeadlessDependencies(DriverPorts{}, nil)
	if err == nil {
		t.Fatal("空端口也装配成功：关键缺失必须拒绝启动")
	}
	for _, want := range []string{"catalog", "reads", "turns", "answers", "observations"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("拒绝文案没点名 %q：%v", want, err)
		}
	}
}

// 编译期断言：假端口真的满足那些接口（写错一个方法名就该在这里红，而不是在装配期）。
var (
	_ port.Catalog      = splitHeadlessCatalog{}
	_ port.Reads        = splitHeadlessReads{}
	_ port.Turns        = splitHeadlessTurns{}
	_ port.Answers      = splitHeadlessAnswers{}
	_ port.Observations = splitHeadlessObservations{}
)
