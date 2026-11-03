//go:build gui

package boot

import (
	"context"
	"errors"
	"fmt"
	hubclient "github.com/RedHuang-0622/seelex/driver/hubclient"
	"io"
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
		Completion:       monoCompletion{owner: components.Conversation.Completion},
		History:          monoHistory{owner: components.Conversation.History},
		ViewSnapshot:     monoViewSnapshot{owner: components.Session.Snapshot},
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
		Turn:             monoTurnControl{owner: components.Runtime.Lifecycle},
		Interaction:      components.Session.Interaction,
		Prompts:          monoPrompts{owner: components.Conversation.PromptStack},
		Perf:             monoPerfReader{owner: components.Admin.Perf},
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
		Schedules:    monoScheduledTasks{owner: components.Runtime.Scheduler},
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
	residency, closeResidency, err := guiResidency(DialDriver, os.Stderr)
	if err != nil {
		return err
	}
	if residency != nil {
		deps.Residency = residency
		defer closeResidency()
	}
	return gui.Run(deps, gui.Options{
		Title: "Seelex", Version: version, StartupWarning: startupWarning,
		AppearancePath: startup.GUIAppearancePath(),
		StartHidden:    startHidden,
	})
}

// guiResidency 拨号取"板还在不在"（`board.shutdown` 那条能力的入口）。
//
// W3：这里原来是"失败一律 stderr + 继续跑"。那把两类完全不同的事混成了一种表现：
//
//	甲 没有任何板（mono 形态）——这是**正常**，不该报错、更不该吓人；
//	乙 有板但不可用（被抢占 / 协议版本不符 / 会话没注册）——这是**关键失败**：
//	   C10 要求拒绝启动并点名原因，因为此时界面上的一切都在说谎。
//
// 判据是错误类别，不是"拨号成功与否"：`boardAbsent` 认下的才算甲，其余一律乙。
func guiResidency(dial dialDriverFunc, warn io.Writer) (port.Residency, func(), error) {
	client, err := dial(context.Background(), DriverDialOptions{
		Kind: "gui", DriverID: "seelex_gui", BuildID: buildinfo.Version, Out: warn,
	})
	if err != nil {
		if boardAbsent(err) {
			fmt.Fprintf(warn, "seelex: 没有可用的板（mono 形态正常，本进程自带 owner）：%v\n", err)
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("residency 关键失败（有板但不可用）：%w", err)
	}
	return client, func() { _ = client.Close() }, nil
}

// dialDriverFunc 让"拨号"可注入：关键/边缘的分流是本函数的判据，不该只能靠真管道验。
type dialDriverFunc func(context.Context, DriverDialOptions) (*hubclient.Client, error)

// boardAbsent 判断这个错误是不是"根本没有板"。
//
// 只认"板不存在"那几种（endpoint 没写 / 二进制没找到 / 拨号连不上）；
// `ErrHubContended`、`ErrHubIncompatible`、`ErrHostNotRegistered` 恰恰说明板**在**、
// 只是不能用——那必须报错，不能当"算了，跑 mono 吧"。
func boardAbsent(err error) bool {
	if errors.Is(err, ErrHubContended) || errors.Is(err, ErrHubIncompatible) || errors.Is(err, ErrHostNotRegistered) {
		return false
	}
	return true
}

// GUI 产物专注桌面形态；TUI 使用不带 gui 标签的独立二进制。
func startTUI(*application.Service) error {
	return fmt.Errorf(`当前二进制未包含 TUI；请使用不带 "gui" 标签构建 TUI 二进制`)
}
