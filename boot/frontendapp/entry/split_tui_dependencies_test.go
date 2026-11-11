//go:build tui

package entry

// split_tui_dependencies_test.go —— TUI 驱动装配的分级行为（D7）。
//
// 标签随被测函数 `splitTUIDependencies` 走 `tui`（M1 标签矩阵：
// docs/2026-11-11-tui-slimming/plan.md——"测试随被测函数/标签走"纪律）。
// 原件在 boot 包（split_tui_ports_test.go 的三条 + split_frontend_test.go 的
// 降级判据），随 M1（docs/2026-11-10-gui-slimming/plan.md）随被测函数迁入
// entry：它们测的是 `splitTUIDependencies`（entry 未导出函数），留在 boot 只能
// 靠 test_facade 转发——test_facade 已随 M1 删除。
//
// 三条分级行为（D7 的真话）：
//
//  1. 关键格（Catalog）置空 → 拒绝启动，且错误文本点名**哪一格 / 哪个 unit / 做不到什么**。
//     为什么必须点名：装配期的人手上只有这一句话，说不出"缺 session.list 就列不出会话"，
//     他就只能去猜是不是产物版本不对。
//  2. 边缘格（Lifecycle）置空 → **不许**拒绝启动（那是把边缘当关键），但**必须**留下降级痕迹。
//  3. 全空（`DriverPortsFromClient(nil)`，生产里也真会出现）→ 五格**全部**被点名后拒绝启动，
//     且边缘格的名字**不许**混进这条致命消息里。
//
// 假端口用"内嵌接口 + 不赋值"：方法集满足，但调用会 panic——本文件不调用它们，
// 只验装配期的分级行为（分级发生在任何一次线上调用之前）。

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	. "github.com/RedHuang-0622/seelex/boot/frontendapp"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/driver/port"
)

type fakeCatalog struct{ port.Catalog }
type fakeReads struct{ port.Reads }
type fakeLifecycle struct{ port.SessionLifecycle }
type fakeTurns struct{ port.Turns }
type fakeAnswers struct{ port.Answers }
type fakeOrphans struct{ port.OrphanDisposals }
type fakeObservations struct{ port.Observations }
type fakeResidency struct{ port.Residency }
type fakeSubagents struct{ port.Subagents }

// fullPorts 给出一份"九格齐全"的聚合体（置空某一格 = 只造那一个缺失）。
func fullPorts() DriverPorts {
	return DriverPorts{
		Catalog:      fakeCatalog{},
		Reads:        fakeReads{},
		Lifecycle:    fakeLifecycle{},
		Turns:        fakeTurns{},
		Answers:      fakeAnswers{},
		Orphans:      fakeOrphans{},
		Observations: fakeObservations{},
		Residency:    fakeResidency{},
		Subagents:    fakeSubagents{},
	}
}

// TestCriticalMissingRefusesStartup 关键格缺一格 = 装配错误，且错误文本要点名三件事。
func TestCriticalMissingRefusesStartup(t *testing.T) {
	ports := fullPorts()
	ports.Catalog = nil
	if missing := ports.Critical(); len(missing) != 1 {
		t.Fatalf("前置：应当只有一格关键缺失，实得 %v", missing)
	}
	var out bytes.Buffer
	deps, client, err := splitTUIDependencies(ports, SplitOptions{Out: &out})
	if err == nil {
		t.Fatalf("关键格 Catalog 置空仍然启动成功（client 非 nil = %v）——D7 要求拒绝启动", client != nil)
	}
	if client != nil || deps.Snapshot != nil {
		t.Errorf("拒绝启动时还交回了非 nil 驱动依赖：调用方会拿着它继续跑")
	}
	// 点名内容三件套：哪一格（catalog）/ 哪个 unit（sessionunit）/ 做不到什么（session.list）。
	for _, want := range []string{"catalog", "sessionunit", "session.list"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("错误文本没点名 %q：%v", want, err)
		}
	}
	t.Logf("关键格缺 → 拒绝启动：%v", err)
}

// TestOptionalMissingDegrades 边缘格缺一格 = 降级可用，但必须留下人话原因。
func TestOptionalMissingDegrades(t *testing.T) {
	ports := fullPorts()
	ports.Lifecycle = nil
	var out bytes.Buffer
	deps, client, err := splitTUIDependencies(ports, SplitOptions{Out: &out})
	if err != nil {
		t.Fatalf("边缘格缺失导致拒绝启动（把边缘当关键了）：%v", err)
	}
	if client == nil || deps.Snapshot == nil {
		t.Fatalf("边缘格缺失时既没拒绝启动、又没交出驱动客户端")
	}
	// 降级痕迹：组合根输出一行，点名哪一格 / 哪个 unit / 哪几个按键退场。
	stderr := out.String()
	for _, want := range []string{"边缘端口缺失", "lifecycle", "sessionunit", "session.create"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("降级原因缺 %q（D7：边缘缺失必须说出原因）：%q", want, stderr)
		}
	}
	t.Logf("边缘格缺 → 降级可用，落盘原因：%s", strings.TrimSpace(stderr))
}

// TestAllCriticalEmptyRefusesStartup 零端口装配：五格关键全部点名后拒绝启动。
func TestAllCriticalEmptyRefusesStartup(t *testing.T) {
	deps, client, err := splitTUIDependencies(DriverPortsFromClient(nil), SplitOptions{})
	if err == nil {
		t.Fatalf("零端口装配仍然启动成功——关键格缺失必须拒绝启动")
	}
	if client != nil || deps.Snapshot != nil {
		t.Errorf("零端口装配还交回了非 nil 驱动依赖")
	}
	// 五格关键（plan §4）逐格点名：名字 + unit。少点名一格，装配期的人就少一处排查起点。
	criticalCells := []struct{ name, unit string }{
		{"catalog", "sessionunit"},
		{"reads", "sessionunit"},
		{"turns", "turnunit"},
		{"answers", "turnunit"},
		{"observations", "boardunit"},
	}
	for _, cell := range criticalCells {
		for _, want := range []string{cell.name, cell.unit} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("致命消息没点名 %q：%v", want, err)
			}
		}
	}
	// 反向：边缘格的**分级条目**不许混进这条致命消息（混了就把边缘当关键，边缘缺失也会拒绝启动）。
	for _, optional := range []string{"lifecycle", "orphans", "residency", "subagents"} {
		if strings.Contains(err.Error(), optional+"（") {
			t.Errorf("边缘格 %q 被写进了关键拒绝消息：关键/边缘两份清单不许混：%v", optional, err)
		}
	}
	t.Logf("零端口 → 拒绝启动并点名五格：%v", err)
}

// TestSplitTUIDependenciesDegradeWithReasonsInsteadOfNilOwners 钉住"降级要说原因，
// 不许交 nil owner"（原件：boot/split_frontend_test.go）。
//
// `splitTUIDependencies` 曾经（合表之前）把四格填成 `monoXxx{owner: nil}`——零值
// components 下那两个适配器会在第一次按键时解引用 nil owner 直接 panic。
// "看起来装配好了"比"明说没有"危险得多。
func TestSplitTUIDependenciesDegradeWithReasonsInsteadOfNilOwners(t *testing.T) {
	deps, client, err := splitTUIDependencies(DriverPorts{
		Catalog:      splitTUIDepsCatalog{},
		Reads:        splitTUIDepsReads{},
		Turns:        splitTUIDepsTurns{},
		Answers:      splitTUIDepsAnswers{},
		Observations: splitTUIDepsObservations{},
	}, SplitOptions{Out: io.Discard})
	if err != nil {
		t.Fatalf("关键端口齐全却装配失败：%v", err)
	}
	if client == nil {
		t.Fatal("TUI 驱动客户端没有创建")
	}

	// 两格 TUI 没有 nil 判据的端口：必须交得出一个**会报错**的实现。
	if deps.Completion == nil {
		t.Fatalf("Completion 交了 nil：tui/types.go 的 currentSuggestions 直接调用它，按 Tab 会 panic")
	}
	if _, err := deps.Completion.Suggestions(context.Background(), ""); err == nil {
		t.Fatalf("TUI split Completion.Suggestions 返回了 nil error：TUI 当前没有快照目录承载面，必须说清原因")
	} else if !strings.Contains(err.Error(), "split") {
		t.Fatalf("补全的降级原因没说清是 split 形态的限制：%v", err)
	}
	if deps.Effort == nil {
		t.Fatalf("Effort 交了 nil：tui/tui.go 的档位键直接调用它，按 Ctrl+E 会 panic")
	}
	if err := deps.Effort.SwitchEffort(context.Background(), "cycle"); err == nil {
		t.Fatalf("SwitchEffort 返回了 nil error：split 形态下档位没有线上方法，必须说清原因")
	}

	// 两格 TUI 有显式 nil 判据的端口：nil 就是本形态的正确值（面板自述"未装配"后退场）。
	if deps.Queue != nil {
		t.Fatalf("Queue 不是 nil：split 形态下它没有来源，填任何实现都是装饰")
	}
	if deps.ToolRecord != nil {
		t.Fatalf("ToolRecord 不是 nil：同上")
	}
}

// —— 上面最后一条判据用的假端口（关键五格的最小空实现）——
//
// 「为什么像却不并」：本文件编译于 `tui` 标签，split_headless_test.go（同包）编译于
// `!gui && !tui`——两个标签集互斥，包内 fixture 不可能被两个标签集同时看到；
// 这五个假端口只能贴在各自的测试文件里（同包同名会冲突）。它们是**测试夹具**不是装配
// 判据（装配判据只有 splitTUIDependencies 一份），同名化也不行（同包同名会冲突）。

type splitTUIDepsCatalog struct{}

func (splitTUIDepsCatalog) ListSessions(context.Context) ([]port.SessionSummary, error) {
	return []port.SessionSummary{}, nil
}

type splitTUIDepsReads struct{}

func (splitTUIDepsReads) Snapshot(context.Context, string, int) (port.Snapshot, error) {
	return port.Snapshot{}, nil
}

func (splitTUIDepsReads) History(context.Context, string, uint64, int) (port.HistoryPage, error) {
	return port.HistoryPage{}, nil
}

type splitTUIDepsTurns struct{}

func (splitTUIDepsTurns) StartTurn(context.Context, port.TurnRequest) (port.TurnReceipt, error) {
	return port.TurnReceipt{Accepted: true}, nil
}

func (splitTUIDepsTurns) StopTurn(context.Context, port.StopRequest) (port.StopReceipt, error) {
	return port.StopReceipt{Accepted: true}, nil
}

type splitTUIDepsAnswers struct{}

func (splitTUIDepsAnswers) AnswerInteraction(context.Context, port.AnswerRequest) (port.AnswerReceipt, error) {
	return port.AnswerReceipt{Accepted: true}, nil
}

type splitTUIDepsObservations struct{}

func (splitTUIDepsObservations) Observe(context.Context, port.ObservationOptions) (<-chan port.Push, error) {
	return make(chan port.Push), nil
}

func (splitTUIDepsObservations) Ack(context.Context, map[string]uint64) error { return nil }

type fakeScheduledActions struct{}

func (fakeScheduledActions) ListScheduledTasksFor(context.Context, string) ([]dto.ScheduledTaskStatus, error) {
	return []dto.ScheduledTaskStatus{}, nil
}

func (fakeScheduledActions) ScheduleTaskFor(context.Context, string, dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error) {
	return nil, nil
}

func (fakeScheduledActions) UpdateScheduledTaskFor(context.Context, string, string, dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error) {
	return nil, nil
}

func (fakeScheduledActions) CancelScheduledTaskFor(context.Context, string, string) error { return nil }

// TestSplitTUIScheduledTasksEdgePort —— M5 侧栏任务读格：驱动客户端**总是**接到
// （整张 `port.ScheduledTaskActions` 的 alias，不开第二份窄口）；装配表没给
// `ScheduledTaskActions` 时，客户端在 List 调用点如实报"未装配"——边缘不当关键，
// 也与 Subagents 的既有口径一致（未装配 = 调用点报错 + 面板自述，不是 nil 装饰）。
func TestSplitTUIScheduledTasksEdgePort(t *testing.T) {
	five := func() DriverPorts {
		return DriverPorts{
			Catalog:      splitTUIDepsCatalog{},
			Reads:        splitTUIDepsReads{},
			Turns:        splitTUIDepsTurns{},
			Answers:      splitTUIDepsAnswers{},
			Observations: splitTUIDepsObservations{},
		}
	}
	deps, _, err := splitTUIDependencies(five(), SplitOptions{Out: io.Discard})
	if err != nil {
		t.Fatalf("关键端口齐全却装配失败：%v", err)
	}
	if deps.ScheduledTasks == nil {
		t.Fatal("驱动客户端应始终接到任务读格（未装配语义由客户端在调用点说出）")
	}
	if _, err := deps.ScheduledTasks.ListScheduledTasksFor(context.Background(), "sess-a"); err == nil ||
		!strings.Contains(err.Error(), "未装配") {
		t.Fatalf("装配表没给 ScheduledTaskActions 时应报\"未装配\"，实得 %v", err)
	}

	ports := five()
	ports.ScheduledTaskActions = fakeScheduledActions{}
	_, client2, err := splitTUIDependencies(ports, SplitOptions{Out: io.Discard})
	if err != nil {
		t.Fatalf("给出 ScheduledTaskActions 后装配失败：%v", err)
	}
	if _, err := client2.ListScheduledTasksFor(context.Background(), "sess-a"); err != nil {
		t.Fatalf("装配表给了 ScheduledTaskActions，List 却失败：%v", err)
	}
}

// 编译期断言：假端口真的满足那些接口（写错一个方法名就该在这里红，而不是在装配期）。
var (
	_ port.Catalog      = splitTUIDepsCatalog{}
	_ port.Reads        = splitTUIDepsReads{}
	_ port.Turns        = splitTUIDepsTurns{}
	_ port.Answers      = splitTUIDepsAnswers{}
	_ port.Observations = splitTUIDepsObservations{}
)
