//go:build gui

package boot

import (
	"context"
	"fmt"
	"os"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/application/assembly"
	"github.com/RedHuang-0622/seelex/application/assembly/componentgraph"
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/gui"
	"github.com/RedHuang-0622/seelex/headless"
	"github.com/RedHuang-0622/seelex/internal/buildinfo"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

func guiAvailable() bool { return gui.Available() }

// guiDependencies 是桌面宿主的装配表：一行一个端口，右值是拥有该用例的组件指针。
//
// 绑定语句本身就是编译期结构断言（左端字段类型是 gui 自己的 consumer 接口、右端是
// 具体 owner 指针），所以这里不写适配器，也不再需要 `_ gui.X = (*owner)(nil)` 一行。
// 每一行右值都是拥有该用例的 owner，前端因此不需要兼容门面或适配器。
func guiDependencies(components componentgraph.Components, runtime *assemble.Runtime) gui.Dependencies {
	return gui.Dependencies{
		Accounts:         monoAccounts{owner: components.Admin.Account},
		Switches:         monoPolicySwitches{owner: components.Policy.Switch},
		Goals:            components.Admin.Goal,
		RoleSettings:     monoRoleSettings{owner: components.Policy.Role},
		Completion:       components.Conversation.Completion,
		History:          monoHistory{owner: components.Conversation.History},
		ViewSnapshot:     components.Session.Snapshot,
		ViewEvents:       components.Session.View,
		Observations:     monoObservations{owner: components.Session.View}, // W2：GUI 事件管道走帧通道
		SessionCatalog:   monoSessionCatalog{owner: components.Session.Query},
		Draft:            monoDraftStarter{owner: components.Session.DraftEntry},
		Resume:           monoSessionResumer{owner: components.Session.Resume},
		Fork:             monoSessionForker{owner: components.Session.Fork},
		Delete:           monoSessionDeleter{owner: components.Session.Delete},
		Archive:          monoSessionArchiver{owner: components.Session.Archive},
		Meta:             monoSessionMetaWriter{owner: components.Session.Meta},
		SessionSubmit:    components.Session.Submit,
		Submission:       components.Conversation.Submission,
		Turn:             components.Runtime.Lifecycle,
		Interaction:      components.Session.Interaction,
		Prompts:          components.Conversation.PromptStack,
		Perf:             components.Admin.Perf,
		MessageEdit:      components.Conversation.EditFork,
		Queue:            monoQueue{owner: components.Conversation.Queue},
		Conversation:     components.Conversation.Unified,
		HistorySearch:    components.Conversation.HistorySearch,
		References:       components.Conversation.Reference,
		WorkspaceCatalog: monoWorkspaceCatalog{owner: components.Workspace.Projects},
		WorkspaceActions: monoWorkspaceActions{owner: components.Workspace.Switch},
		// Composer：图片附件的 owner 在引擎侧（会话媒体分区 + 随图队列），
		// 应用层不认识它，所以这一格由组合根直接从 Runtime 取——不是"绕过端口"，
		// 端口形状仍由 gui 声明，这行赋值就是它的编译期断言。
		Composer:     runtime.ComposerMedia(),
		Schedules:    components.Runtime.Scheduler,
		WorkItems:    monoWorkItems{owner: components.Execution.WorkItem},
		Subagents:    monoSubagentInspector{owner: components.Execution.Subagent},
		RoleSessions: monoRoleSessionReader{owner: components.Policy.RoleSessions},
		ToolRecords:  monoToolRecords{owner: components.Execution.ToolRecords},
		SessionSSH:   components.Session.SSH,
	}
}

// startGUI 拥有 GUI 形态的构造与关闭顺序：headless 冒烟控制面（只在
// SEELEX_HEADLESS_PORT 设置时启动）随 GUI 一起起、一起停，窗口生命周期
// 由 gui.Run 持有。这条顺序此前写在 gui/run_wails.go 里，等于让前端包
// 决定装配次序；组合根是唯一允许做这件事的位置。
//
// startHidden 来自 `-tray`（wi-p4-gui-tray）：不显窗口、只留托盘图标。
func startGUI(service *application.Service, runtime *assemble.Runtime, startupWarning, version string, startHidden bool) error {
	components := assembly.ComponentsFor(service)
	stopHeadless, err := headless.StartIfRequested(headlessDependencies(components))
	if err != nil {
		return err
	}
	defer stopHeadless()
	deps := guiDependencies(components, runtime)
	// 驱动面的收工口（P2）：GUI 只接这一格。接上了，"托盘退出"才是一次真级联
	// （板把在册宿主收干净 → 本进程再退）；接不上（没有板子 / mono 形态）就是 nil，
	// 退出退回"只断连接"——这是本阶段的回滚口径。
	if residency, closeResidency := guiResidency(); residency != nil {
		deps.Residency = residency
		defer closeResidency()
	}
	return gui.Run(deps, gui.Options{
		Title: "Seelex", Version: version, StartupWarning: startupWarning,
		AppearancePath: startup.GUIAppearancePath(),
		StartHidden:    startHidden,
	})
}

// guiResidency 尝试接上驱动器（`board.shutdown` 的调用方）。
//
// 为什么可以失败而不报错：GUI 在 mono 形态下**没有板子**是正常态（历史默认）。
// 这时退出只断连接、不级联，行为与 P1 之前逐字相同——而不是"起不来"。
// 失败原因写一行到 stderr：`board.shutdown` 发不出去时，人至少要能从日志里知道
// "这次退出没有级联"。
func guiResidency() (port.Residency, func()) {
	client, err := DialDriver(context.Background(), DriverDialOptions{
		Kind: "gui", DriverID: "seelex_gui", BuildID: buildinfo.Version, Out: os.Stderr,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "seelex: 没有可用的板子（%v）；本次退出口只断连接、不级联\n", err)
		return nil, nil
	}
	return client, func() { _ = client.Close() }
}

// GUI 产物专注桌面形态；TUI 使用不带 gui 标签的独立二进制。
func startTUI(*application.Service) error {
	return fmt.Errorf(`当前二进制未包含 TUI；请使用不带 "gui" 标签构建 TUI 二进制`)
}
