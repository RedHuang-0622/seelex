//go:build !gui

package boot

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/application/assembly"
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/tui"
)

func guiAvailable() bool { return false }

func startGUI(*application.Service, *assemble.Runtime, string, string, bool) error {
	return fmt.Errorf(`当前二进制未包含 GUI；请使用 go run -tags "gui,desktop,production" . -frontend gui`)
}

// tuiDependencies 是 TUI 的**驱动装配表**：十个端口，一行一个 owner。
//
// 为什么现在还不是 hubclient：`tui` 的端口类型全部来自契约层（`contract/protocol`
// 的 `Snapshot`、`contract/dto` 的 `Suggestion`、`kernel/event` 的 `Subscription`），
// 已经不再引用 `application.Snapshot` 这类进程内共享类型的**包**，所以
// `go list -deps ./tui` 的实现包计数为 0（判据 1，见 `test/tui_imports_test.go`）。
//
// 但**驱动进程真正连板子**还缺两块，缺任何一块都会留下"编译得过、跑起来是空的"
// 中间态，所以本轮不切：
//
//  1. 板子的只读面还没接到 store（`application/hub.SessionReads` 未装配，
//     `boot/hub.go` 的 `Reads` 为 nil）：`session.snapshot` / `session.history`
//     在真 hub 上仍回 `METHOD_NOT_IMPLEMENTED`。此时把 Snapshot/History 换成
//     `driver/port.Reads` 的 hubclient 实现，TUI 的历史与快照必然为空。
//  2. 四个端口（Completion / Effort / Queue / ToolRecord）**没有任何线上方法**；
//     切到远端它们只能为 nil，补全列表、档位旋钮、队列编辑、工具记录看板会同时
//     整块退场——这是可见行为变化，不是分层重构该顺手改的东西。
//
// 因此切换点是**这一个函数**：`wi-p4-store-reads` 落地后，把 Snapshot/History/
// Interaction/Submission/Lifecycle/Events 六项换成 `drvHub.PortReads/PortTurns/
// PortObservations/PortAnswers`（形状已在 `driver/port` 里定好），其余四项保持显式
// nil（界面按既有判据退场），`tui` 包不需要再改一行。
func tuiDependencies(components assembly.Components) tui.Dependencies {
	return tui.Dependencies{
		Snapshot:    components.Session.Snapshot,
		Events:      components.Session.View,
		Submission:  components.Conversation.Submission,
		Completion:  components.Conversation.Completion,
		Interaction: components.Session.Interaction,
		Lifecycle:   components.Runtime.Lifecycle,
		Effort:      components.Policy.Switch,
		History:     components.Conversation.History,
		Queue:       components.Conversation.Queue,
		ToolRecord:  components.Execution.ToolRecords,
	}
}

func InitTUI(service *application.Service) tui.Model {
	return tui.NewModel(tuiDependencies(assembly.ComponentsFor(service)))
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
