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

// 驱动形态的装配表**不在这里**：它在 `boot/split_frontend_tui.go` 的
// `splitTUIDependencies`（一行一个端口：七行接板，四行按 D7 明说"没有"）。
// 本文件只剩 mono 形态的装配与两个入口（InitTUI / StartTUI）。
//
// 为什么合成一处：同一个"驱动形态 TUI"曾经有两张表（本文件的 `tuiDependencies`
// 与 split 入口各一张），那正是 D17 禁的第二份"哪个端口由谁交"。

// TUIDriverModel 是驱动形态的**唯一装配点**：拨号 → 折端口 → 建模型。
//
// 前提是"板子已在跑"（`SEELEX_TUI_HUB=1` 的过渡路径与 `test/tui_hub_wire_test.go`
// 都是这个前提）；`-topology=split` 的入口走 `SplitAttachTUI`——同一个
// `attachSplitTUI`，只多一步"保证板子在"（EnsureSplitBoard）。
func TUIDriverModel(stateDir string, out io.Writer) (tui.Model, *TUIHub, error) {
	attached, err := attachSplitTUI(context.Background(), SplitOptions{StateDir: stateDir, Out: out})
	if err != nil {
		return tui.Model{}, nil, err
	}
	return attached.model, attached.hub, nil
}

// tuiLocalDependencies 是 **mono** 形态的进程内装配表（十一个端口全是 owner）。
//
// 它存在的理由只有一个：mono 是 P0–P2 的回滚点，前端进程自己承载引擎。
// 驱动形态不再复用这张表——`-topology=split` 走 `splitTUIDependencies`
// （boot/split_frontend_tui.go）。W8 第二步（split 转缺省）把 mono 也接上驱动面之后，
// 本函数、`tuiDriverMode` 与 `SEELEX_TUI_HUB` 一起删。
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
	model, _, err := TUIDriverModel("", os.Stderr)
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
