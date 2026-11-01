package assembly

import "github.com/RedHuang-0622/seelex/application/assembly/componentgraph"

// ComponentsFor 把内部组件图映射成对外只读投影。
//
// 类型声明（Components 与七个分组结构、可选写侧槽位）归
// `application/assembly/componentgraph`；本函数是两者之间**唯一的胶水**：
// 它只读 Service 的装配期字段，不做判定、不持锁、不写状态。装配根之外的
// 调用方（boot / 测试）读的是 componentgraph 那张图，而不是母包的内部图。
func ComponentsFor(service *Service) componentgraph.Components {
	if service == nil {
		return componentgraph.Components{}
	}
	return componentgraph.Components{
		Admin: componentgraph.AdminComponents{
			Account:     service.components.adminApplication,
			Goal:        service.components.goalApplication,
			GoalRuntime: service.components.goal,
			Review:      service.components.reviewApplication,
			Perf:        service.components.perfStatsApplication,
		},
		Conversation: componentgraph.ConversationComponents{
			Unified:          service.components.conversationSession,
			Queue:            service.components.conversationQueue,
			Stream:           service.components.conversationStreamRuntime,
			Input:            service.components.input,
			Submission:       service.components.submission,
			Completion:       service.components.completionApplication,
			Context:          service.components.context,
			ProviderRecovery: service.components.providerRecovery,
			Compaction:       service.components.contextCompactionApplication,
			CompactionGate:   service.components.contextCompactionGate,
			ContextHistory:   service.components.history,
			History:          service.components.conversationHistoryQuery,
			HistorySearch:    service.components.historySearchApplication,
			EditFork:         service.components.editFork.application,
			Annotation:       service.components.editFork.annotation,
			TurnStart:        service.components.conversationTurn.start,
			TurnBudget:       service.components.conversationTurn.budget,
			PromptStack:      service.promptStack,
			Prompts:          service.components.prompts,
			TurnProjection:   service.components.conversationTurn.projection,
			Reference:        service.components.referenceApplication,
		},
		Session: componentgraph.SessionComponents{
			Query:                service.components.sessionQuery,
			Interaction:          service.components.interactions.resolve,
			InteractionObserver:  service.components.interactions.observe,
			Fork:                 service.components.forkApplication,
			Submit:               service.components.submitApplication,
			Archive:              service.components.sessionArchive,
			Delete:               service.components.sessionDelete,
			DraftEntry:           service.components.sessionDrafts.entry,
			DraftSubmission:      service.components.sessionDrafts.submission,
			DraftMaterialization: service.components.sessionDrafts.materialization,
			Lifecycle:            service.components.sessionLifecycle,
			Meta:                 service.components.sessionMetaApplication,
			Resume:               service.components.sessionResume,
			SSH:                  service.components.sessionSSHApplication,
			Release:              service.components.sessionReleaseApplication,
			HistoryRuntime:       service.components.sessionHistoryRuntime,
			Domain:               service.sessions,
			Residency:            service.components.residencyRuntime,
			Runtime:              service.components.sessions,
			View:                 service.components.view,
			Snapshot:             service.components.frontendSnapshot,
		},
		Execution: componentgraph.ExecutionComponents{
			WorkItem:         service.components.executionApplication,
			RoleActivity:     service.components.roleActivity,
			ProjectBoard:     service.components.projectBoardQuery,
			ProjectBoardSink: service.components.projectBoard,
			WorkTable:        service.components.workTableRuntime,
			Subagent:         service.components.subagentApplication,
			SubagentView:     service.components.subagent,
			Tasks:            service.components.tasks,
			TerminalHandler:  service.components.terminalHandler,
			ToolRecords:      service.toolRecords,
		},
		Workspace: componentgraph.WorkspaceComponents{
			Projects: service.components.workspaceApplication,
			Switch:   service.components.workspace,
		},
		Policy: componentgraph.PolicyComponents{
			Switch:        service.components.policyApplication,
			Role:          service.components.roleApplication,
			RoleSessions:  service.components.roleSessions,
			EffortManager: service.effortManager,
			Knobs:         service.knobs,
		},
		Runtime: componentgraph.RuntimeComponents{
			Runtime:          service.components.runtimeApplication,
			Commands:         service.commands,
			Scheduler:        service.components.schedulerApplication,
			ScheduledRun:     service.components.scheduledRunApplication,
			ScheduledSession: service.components.scheduledSessionApplication,
			Lifecycle:        service.components.lifecycleApplication,
			FaultGuard:       service.components.faultGuardApplication,
		},
	}
}
