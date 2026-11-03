//go:build !gui

package boot

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/application/assembly"
	"github.com/RedHuang-0622/seelex/application/assembly/componentgraph"
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/tui"
)

func guiAvailable() bool { return false }

func startGUI(*application.Service, *assemble.Runtime, string, string, bool) error {
	return fmt.Errorf(`当前二进制未包含 GUI；请使用 go run -tags "gui,desktop,production" . -frontend gui`)
}

// tuiDependencies 是 TUI 的**驱动装配表**：一行一个 owner。
//
// 七个端口已经切到线上实现：六个主端口（wi-p4-tui-swap）加子代理读面
// （wi-m3-wire），右值都是 `*TUIHub`，它背后是 `driver/port` + `driver/hubclient`，
// 一条命令一行帧、一次事件一次重取快照。因此这七行不再认识 `application.*` 的
// 任何 owner。
//
// 剩下四行（Completion / Effort / Queue / ToolRecord）**刻意不动**：这四个
// 端口还没有任何线上方法（`contract/hub/methods.go` 里驱动侧的 16 个方法常量逐个
// 对照，没有补全 / 档位 / 队列 / 工具记录的任何一条），切到远端只能给 nil，补全列表 /
// 档位旋钮 / 队列编辑 / 工具记录看板会同时整块退场——那是可见行为变化，属于
// **P6 待补协议**（缺口清单见 `docs/2026-11-02-tui-hub-driver/README.md` §5）。
// 它们自 D23 起各自经一行形状适配器交出来（owner 不读 `ctx`，端口面统一带 `ctx`），
// 适配器不改变"仍是进程内 owner"这一事实。
func tuiDependencies(components componentgraph.Components, hub *TUIHub) tui.Dependencies {
	return tui.Dependencies{
		Snapshot:    hub, // session.snapshot      → protocol.Snapshot 投影
		Events:      hub, // observer.register     → event.Subscription
		Submission:  hub, // turn.on               → turn.on 回执
		Completion:  monoCompletion{owner: components.Conversation.Completion},
		Interaction: hub, // interaction.answer    → interaction.answer 回执
		Lifecycle:   hub, // turn.off              → turn.off 回执
		Effort:      monoPolicySwitches{owner: components.Policy.Switch},
		History:     hub, // session.history       → 接缝去重后的窗口
		Queue:       monoQueue{owner: components.Conversation.Queue},
		ToolRecord:  monoToolRecords{owner: components.Execution.ToolRecords},
		Subagents:   hub, // execution.subagent_list → 子代理摘要（Alt+S 面板）
	}
}

// tuiLocalDependencies 是**P4 过渡态**的进程内装配表：板子不可达时的退路。
//
// 为什么这一轮还留着它：驱动形态要能回答"发一条消息"就必须有宿主正在承载该会话
// （`turn.on` 只路由给宿主），而"一会话一进程"的宿主注册（sessiond）与 TUI 的
// 从属关系要到 P5/P6 才收口。此时若把 TUI 直接钉死在驱动形态上，没有板子/没有
// 宿主时 TUI 会整块不可用——那是把里程碑判据"TUI 全程可用"当场打红。
//
// 因此本轮的开关是**显式**的：`SEELEX_TUI_HUB=1` 才走驱动形态（板子必须已在跑），
// 缺省仍是进程内装配（与 P4 之前逐字相同）。P6 收口时删掉本函数与开关，
// 让 `tuiDependencies` 成为唯一装配表。
// TUIDriverModel 是驱动形态的**唯一装配点**：拨号 → 装六个线上端口 → 建模型。
//
// `InitTUI`（`SEELEX_TUI_HUB=1` 那条路）与端到端判据用例
// （`test/tui_hub_wire_test.go`）走的是同一个函数——"用例证明的"与"用户按到的"
// 因此是同一条装配，不是两份看起来差不多的代码。
//
// components 允许为空值（四个尚未上线的端口为 nil，界面按既有判据退场）——
// 驱动形态正是"没有引擎"的那条路，构造时不该要求一份 application 装配。
func TUIDriverModel(components componentgraph.Components, stateDir string, out io.Writer) (tui.Model, *TUIHub, error) {
	client, err := DialTUIHub(context.Background(), TUIHubDialOptions{
		StateDir: stateDir, DriverID: "seelex-tui", Kind: "tui", Out: out,
	})
	if err != nil {
		return tui.Model{}, nil, err
	}
	hub, err := NewTUIHub(TUIHubPortsFromClient(client), TUIHubOptions{DriverID: "seelex-tui", Out: out})
	if err != nil {
		_ = client.Close()
		return tui.Model{}, nil, err
	}
	return tui.NewModel(tuiDependencies(components, hub)), hub, nil
}

func tuiLocalDependencies(components componentgraph.Components) tui.Dependencies {
	return tui.Dependencies{
		Snapshot:    monoViewSnapshot{owner: components.Session.Snapshot},
		Events:      components.Session.View,
		Submission:  components.Conversation.Submission,
		Completion:  monoCompletion{owner: components.Conversation.Completion},
		Interaction: components.Session.Interaction,
		Lifecycle:   monoTurnControl{owner: components.Runtime.Lifecycle},
		Effort:      monoPolicySwitches{owner: components.Policy.Switch},
		History:     monoHistory{owner: components.Conversation.History},
		Queue:       monoQueue{owner: components.Conversation.Queue},
		ToolRecord:  monoToolRecords{owner: components.Execution.ToolRecords},
	}
}

// tuiDriverMode 报告这次启动要不要走驱动形态（连板子）。
//
// 只认显式开关：板子缺席时按下回车不该变成一句 `turn.on 失败`。
func tuiDriverMode() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SEELEX_TUI_HUB"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func InitTUI(service *application.Service) tui.Model {
	components := assembly.ComponentsFor(service)
	if !tuiDriverMode() {
		return tui.NewModel(tuiLocalDependencies(components))
	}
	model, _, err := TUIDriverModel(components, "", os.Stderr)
	if err != nil {
		// 显式要求了驱动形态却没连上：不静默退回进程内——那会让"我明明开了驱动
		// 形态"变成一句无从核对的错觉。退路与原因都打在人看得见的地方。
		fmt.Fprintf(os.Stderr, "SEELEX_TUI_HUB=1 但连不上控制板（%v）；退回进程内装配\n", err)
		return tui.NewModel(tuiLocalDependencies(components))
	}
	return model
}

func startTUI(service *application.Service) error {
	return StartTUI(InitTUI(service))
}

func StartTUI(model tui.Model) error {
	program := tea.NewProgram(model, tea.WithAltScreen())
	if _, err := program.Run(); err != nil {
		return fmt.Errorf("TUI 错误: %w", err)
	}
	return nil
}
