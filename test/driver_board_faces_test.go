package test

// driver_board_faces_test.go —— wi-m2-board-face（D25）的判据。
//
// 「三处」的口径与 `driver_session_turn_faces_test.go` 同一份：
//
//	①板侧 handler（`application/hub/server` 的方法表）
//	②驱动 wire 实现（`driver/hubclient`）
//	③端口声明（`driver/port` + `boot.DriverPorts`）
//
// 本文件覆盖 board 面的三格，逐格给出真实调用方（都是按键路径，不是"将来会有"）：
//
//	| 端口那一格                    | 真实调用方（文件:行）                                   |
//	| `port.ToolRecords.Board`      | `gui/bridge.go` 的 `Bridge.ToolRecordBoard`（GUI 工具记录看板）· `headless/headless.go` 的 `"ToolRecordBoard"`（headless 控制面）· `tui/tool_record_panel.go`（TUI 工具面板） |
//	| `port.WorkItems.SessionLive`  | `gui/bridge.go` 的 `Bridge.TeammateSessionLive`（teammate 实时视图） |
//	| `port.WorkItems.SessionPage`  | `gui/bridge.go` 的 `Bridge.TeammateSessionLivePage`（同一面板翻页） |
//
// 三格的结论（本轮逐条实测，可复核）：
//
//  1. **三格在线上都没有名字**：`contract/hub` 里按 unit 前缀零条
//     （`tool_record.*` / `work_item.*` 两个前缀在驱动方法表与板的方法表里都是 0），
//     `driver/hubclient` 也不实现这两个端口。要接驱动面得先补协议方法 + 升
//     ProtoVersion（C3）；本轮明令"不新增协议方法" ⇒ 一轮之内做不到"三处齐"。
//  2. `board-migration-plan.md` §3 的 unit 表只给了 `tool_record.board` 一格；
//     `SessionLive` / `SessionPage` 属 `workitemunit`，而 §3 给该 unit 定的是
//     `work_item.{board,write}`——这两个读面格**连计划名都没有**。按 D25
//     「非必要不新增方法」，给它们现编名字比不接更贵。
//  3. 三个真实调用方今天全走**进程内** owner：`guiDependencies` 把 `WorkItems` /
//     `ToolRecords` 一行绑到 `monoWorkItems` / `monoToolRecords`（本地 assembly），
//     `boot.DriverPorts` 里没有这两格。也就是说 split 形态下今天没有任何一条按键
//     路径会向驱动要它们——现在接上就是 D17 说的"先摆出来就是装饰"。
//
// 所以本轮交付的是**判据本身**：把三格的三处状态钉成机器可判。任何"只补一半"
// （只加契约常量 / 只加 hubclient 实现 / 只给 `DriverPorts` 加字段）都会立刻红，
// 并且红的消息会点名"该同时改哪几处、该配哪条真管道用例"。要接时照它改。

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// boardFace 是 board 面三处对照表的一行。
type boardFace struct {
	unit string // 迁移计划里的 unit 名（§2.1）
	port string // 端口那一格
	// prefix 是这一格所属 unit 在驱动方法面上的名字前缀：板上按 unit 命名
	// （`session.*` / `turn.*` / `tool_record.*`），所以"前缀零条"就是
	// "这个 unit 还没上驱动面"的机器口径。
	prefix string
	// probe 是这个 unit 的计划名（§3 表原文），用来证明"名字也发不出去"。
	// 它**不是**新增提议：写在这里是为了让"没有名字"这件事可判，而不是为了注册。
	probe []string
}

// boardReadFaces 是交付物里那张表，一格一行。
func boardReadFaces() []boardFace {
	return []boardFace{
		{
			unit:   "toolrecordunit",
			port:   "port.ToolRecords.Board",
			prefix: "tool_record.",
			probe:  []string{"tool_record.board"},
		},
		{
			unit:   "workitemunit",
			port:   "port.WorkItems.SessionLive",
			prefix: "work_item.",
			probe:  []string{"work_item.board", "work_item.write"},
		},
		{
			unit:   "workitemunit",
			port:   "port.WorkItems.SessionPage",
			prefix: "work_item.",
			probe:  []string{"work_item.board", "work_item.write"},
		},
	}
}

// TestBoardReadFacesArePinned 钉住"三处必须同时有或同时没有"这条纪律。
func TestBoardReadFacesArePinned(t *testing.T) {
	driverMethods := contracthub.DriverToBoardMethods()
	implemented := hubsrv.ImplementedMethods()

	for _, face := range boardReadFaces() {
		if face.unit == "" || face.port == "" || face.prefix == "" {
			t.Errorf("%s: 对照表有空列（unit / 端口 / 前缀都要点名）", face.port)
			continue
		}
		if onDriver := methodsWithPrefix(driverMethods, face.prefix); len(onDriver) != 0 {
			t.Errorf("%s: 驱动方法表里已经有 %s 的方法 %v —— 这一格接线了，本文件的三处对照与调用方表必须同步",
				face.port, face.prefix, onDriver)
		}
		if onBoard := methodsWithPrefix(implemented, face.prefix); len(onBoard) != 0 {
			t.Errorf("%s: 板上已经有 %s 的 handler %v —— 契约与板只补了板这一半",
				face.port, face.prefix, onBoard)
		}
		t.Logf("%s（%s）：契约✗ 板✗ 驱动✗ → 今天只有进程内 owner；要接先记账 + 升 ProtoVersion",
			face.port, face.unit)
	}

	// 半截接线的另两种形态：hubclient 悄悄实现了端口，或者 DriverPorts 悄悄长了字段。
	// 两者都会让"面板能显示、但数据来自空投影"这类最难查的缺陷成立。
	if _, ok := any((*hubclient.Client)(nil)).(port.ToolRecords); ok {
		t.Errorf("hubclient 实现了 port.ToolRecords，但板上没有对应方法（驱动会打到不存在的方法上）")
	}
	if _, ok := any((*hubclient.Client)(nil)).(port.WorkItems); ok {
		t.Errorf("hubclient 实现了 port.WorkItems，但板上没有对应方法（驱动会打到不存在的方法上）")
	}
	portsType := reflect.TypeOf(boot.DriverPorts{})
	for _, target := range []reflect.Type{
		reflect.TypeOf((*port.ToolRecords)(nil)).Elem(),
		reflect.TypeOf((*port.WorkItems)(nil)).Elem(),
	} {
		for index := 0; index < portsType.NumField(); index++ {
			if portsType.Field(index).Type != target {
				continue
			}
			t.Errorf("boot.DriverPorts.%s 已经是 %s —— 接线了就必须同时有板侧 handler 与真管道用例，并改这张对照表",
				portsType.Field(index).Name, target)
		}
	}
}

// TestBoardReadFacesHaveNoWireName 是 board 面三格的真管道判据。
//
// 每格一条：先证明它的计划名在驱动侧**连帧都组不出来**（`NewRequestFrame` 在拨号
// 之前就按契约方法表拒了，所以板上永远不会收到一条野方法名），再在同一条**真连接**
// 上走一次 `session.list` 往返——把"这一格缺"与"链路坏了"分开。三条都过 = 三格
// 确实没有线上名字，而不是恰好没测到。
func TestBoardReadFacesHaveNoWireName(t *testing.T) {
	client, _, _ := startDriverBoard(t)
	ctx := context.Background()

	for _, face := range boardReadFaces() {
		face := face
		t.Run(face.port, func(t *testing.T) {
			if len(face.probe) == 0 {
				t.Fatalf("%s: 对照表没给探针名（这一格的判据会变成空转）", face.port)
			}
			for _, name := range face.probe {
				reply, err := client.Call(ctx, name, nil)
				var unknown *contracthub.UnknownMethodError
				if !errors.As(err, &unknown) {
					t.Fatalf("%s: 驱动把 %q 组成了帧（reply=%+v err=%v）—— 这个名字已经进契约了，"+
						"本文件的三处对照、调用方表与真管道用例都要跟着改", face.port, name, reply, err)
				}
				if unknown.Method != name {
					t.Fatalf("%s: UnknownMethodError 点名的是 %q，不是 %q", face.port, unknown.Method, name)
				}
			}
			// 链路活着：上一条拒绝是"板上没有这个名字"，不是"连接死了"。
			if _, err := client.ListSessions(ctx); err != nil {
				t.Fatalf("%s: 拒绝之后 session.list 往返失败（链路坏了，不能证明这一格缺什么）: %v",
					face.port, err)
			}
			t.Logf("%s：探针 %v 全部 UNKNOWN_METHOD；同一连接 session.list 往返正常",
				face.port, face.probe)
		})
	}
}

// methodsWithPrefix 按 unit 前缀过滤方法名（空切片 = 这个 unit 还没上驱动面）。
func methodsWithPrefix(methods []string, prefix string) []string {
	if prefix == "" {
		return nil
	}
	matched := make([]string, 0, len(methods))
	for _, method := range methods {
		if strings.HasPrefix(method, prefix) {
			matched = append(matched, method)
		}
	}
	return matched
}
