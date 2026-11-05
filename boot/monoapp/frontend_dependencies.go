package monoapp

import (
	"github.com/RedHuang-0622/seelex/application/assembly/componentgraph"
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/gui"
)

// GUIDependencies 是桌面宿主唯一的进程内装配表：一行一个端口，右值是拥有
// 该用例的组件指针。测试与 GUI 启动共用这一份表，避免 live 冒烟复制装配。
func GUIDependencies(components componentgraph.Components, runtime *assemble.Runtime) gui.Dependencies {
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
		// Composer 的 owner 在引擎侧，组合根直接从 Runtime 取；GUI 仍只消费端口。
		Composer:     runtime.ComposerMedia(),
		Schedules:    monoScheduledTasks{owner: components.Runtime.Scheduler},
		WorkItems:    monoWorkItems{owner: components.Execution.WorkItem},
		Subagents:    monoSubagentInspector{owner: components.Execution.Subagent},
		RoleSessions: monoRoleSessionReader{owner: components.Policy.RoleSessions},
		ToolRecords:  monoToolRecords{owner: components.Execution.ToolRecords},
		SessionSSH:   components.Session.SSH,
	}
}
