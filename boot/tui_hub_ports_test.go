package boot_test

// tui_hub_ports_test.go —— **D7 分级的真话**：关键格缺 = 拒绝启动并点名，边缘格缺 = 降级但说原因。
//
// 这里钉的不是"NewTUIHub 会不会返回 error"（那是 `err != nil` 级的空判据：把关键当边缘、
// 把边缘当关键、只报一句"端口缺失"都能过）。三条用例各自钉住判据的**内容**：
//
//  1. 关键格（Catalog）置空 → 拒绝启动，且错误文本点名**哪一格 / 哪个 unit / 做不到什么**。
//     为什么必须点名：装配期的人手上只有这一句话，说不出"缺 session.list 就列不出会话"，
//     他就只能去猜是不是产物版本不对（兼容矩阵在 boot/residency.go）。
//  2. 边缘格（Lifecycle）置空 → **不许**拒绝启动（那是把边缘当关键），但**必须**留下降级痕迹
//     （帧日志一行 + Out 一行，生产 Out 是 stderr）：D7 对边缘的要求是"兜底顶着，但说出原因"。
//  3. 全空（`DriverPortsFromClient(nil)`，生产里也真会出现）→ 五格**全部**被点名后拒绝启动，
//     且边缘格的名字**不许**混进这条致命消息里（两份清单混成一张，调用方就只能二选一：
//     要么对边缘也拒绝启动，要么对关键也继续跑）。
//
// 假端口用"内嵌接口 + 不赋值"：方法集满足，但调用会 panic——本文件不调用它们，
// 只验装配期的分级行为（分级发生在任何一次线上调用之前）。

import (
	"bytes"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/boot"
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
func fullPorts() boot.DriverPorts {
	return boot.DriverPorts{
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
	hub, err := boot.NewTUIHub(ports, boot.TUIHubOptions{Out: &out})
	if err == nil {
		t.Fatalf("关键格 Catalog 置空仍然启动成功（hub 非 nil = %v）——D7 要求拒绝启动", hub != nil)
	}
	if hub != nil {
		t.Errorf("拒绝启动时还交回了非 nil hub：调用方会拿着它继续跑")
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
	hub, err := boot.NewTUIHub(ports, boot.TUIHubOptions{Out: &out})
	if err != nil {
		t.Fatalf("边缘格缺失导致拒绝启动（把边缘当关键了）：%v", err)
	}
	if hub == nil {
		t.Fatalf("边缘格缺失时既没拒绝启动、又没交出 hub")
	}
	// 降级痕迹：帧日志一行（界面侧可读）+ Out 一行（生产是 stderr）。两处都要有，
	// 少一处就等于"降级了但没人知道"。名字要说出哪一格 / 哪个 unit / 哪几个按键退场。
	frameLog := strings.Join(hub.FrameLog(), "\n")
	stderr := out.String()
	for where, logged := range map[string]string{"FrameLog": frameLog, "Out": stderr} {
		for _, want := range []string{"边缘端口未装配", "lifecycle", "sessionunit", "session.create"} {
			if !strings.Contains(logged, want) {
				t.Errorf("%s 里的降级原因缺 %q（D7：边缘缺失必须说出原因）：%q", where, want, logged)
			}
		}
	}
	t.Logf("边缘格缺 → 降级可用，落盘原因：%s", strings.TrimSpace(frameLog))
}

// TestAllCriticalEmptyRefusesStartup 零端口装配：五格关键全部点名后拒绝启动。
func TestAllCriticalEmptyRefusesStartup(t *testing.T) {
	hub, err := boot.NewTUIHub(boot.DriverPortsFromClient(nil), boot.TUIHubOptions{})
	if err == nil {
		t.Fatalf("零端口装配仍然启动成功——关键格缺失必须拒绝启动")
	}
	if hub != nil {
		t.Errorf("零端口装配还交回了非 nil hub")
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
	// 判据用"名字（"这个形状，而不是裸名字：消息里本来就带 `boot/residency.go` 这种路径，
	// 裸子串会把一句正常的排查提示判成误报。
	for _, optional := range []string{"lifecycle", "orphans", "residency", "subagents"} {
		if strings.Contains(err.Error(), optional+"（") {
			t.Errorf("边缘格 %q 被写进了关键拒绝消息：关键/边缘两份清单不许混：%v", optional, err)
		}
	}
	t.Logf("零端口 → 拒绝启动并点名五格：%v", err)
}
