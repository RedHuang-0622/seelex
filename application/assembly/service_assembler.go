package assembly

import (
	"context"
	"fmt"
	"github.com/RedHuang-0622/seelex/application/assembly/componentgraph"
	applicationconversation "github.com/RedHuang-0622/seelex/application/conversation"
	context_runtime "github.com/RedHuang-0622/seelex/application/conversation/context"
	"github.com/RedHuang-0622/seelex/application/event"
	applicationexecution "github.com/RedHuang-0622/seelex/application/execution"
	subagentview "github.com/RedHuang-0622/seelex/application/execution/subagentview"
	applicationtable "github.com/RedHuang-0622/seelex/application/execution/table"
	"github.com/RedHuang-0622/seelex/application/execution/taskcontext"
	applicationtoolrecord "github.com/RedHuang-0622/seelex/application/execution/toolrecord"
	applicationgoal "github.com/RedHuang-0622/seelex/application/goal"
	applicationinput "github.com/RedHuang-0622/seelex/application/input"
	applicationpolicy "github.com/RedHuang-0622/seelex/application/policy"
	"github.com/RedHuang-0622/seelex/application/prompt"
	applicationsession "github.com/RedHuang-0622/seelex/application/session"
	applicationsessionfork "github.com/RedHuang-0622/seelex/application/session/fork"
	applicationsessionhistory "github.com/RedHuang-0622/seelex/application/session/history"
	applicationsessionresidency "github.com/RedHuang-0622/seelex/application/session/residency"
	"github.com/RedHuang-0622/seelex/application/session/runtime"
	session "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/application/session/viewstate"
	applicationwindow "github.com/RedHuang-0622/seelex/application/window"
	switchworkspace "github.com/RedHuang-0622/seelex/application/workspace/switch"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/state"
	worktable "github.com/RedHuang-0622/seelex/kernel/worktable"
	"strings"
	"time"
)

type serviceAssembler struct {
	deps  contract.Dependencies
	ports ExternalPorts
}

type taskPromptPort struct {
	promptStack   *prompt.PromptStack
	effortManager *prompt.EffortManager
}

func (p taskPromptPort) CurrentEffort() string {
	return p.effortManager.Current()
}

func (p taskPromptPort) ClearSkillLayers() {
	p.promptStack.ClearKind("skill")
}

func (p taskPromptPort) PushSkillLayer(kind, name, text string) {
	p.promptStack.Push(kind, name, text)
}

func (assembler serviceAssembler) assemble() (*Service, error) {
	if err := validateDependencies(assembler.deps); err != nil {
		return nil, err
	}
	if assembler.ports.HistoryWindow == nil {
		return nil, fmt.Errorf("application: history window assembler is required")
	}
	if assembler.ports.Residency == nil {
		return nil, fmt.Errorf("application: residency port is required")
	}
	if assembler.ports.ConversationStream == nil {
		return nil, fmt.Errorf("application: conversation stream port is required")
	}
	if assembler.ports.AccountWindow == nil {
		return nil, fmt.Errorf("application: account window policy is required")
	}
	if assembler.ports.SkillActivation == nil {
		return nil, fmt.Errorf("application: skill activation port is required")
	}
	if assembler.ports.SessionRecords == nil {
		return nil, fmt.Errorf("application: session records port is required")
	}
	if assembler.ports.ErrorPresentation == nil {
		return nil, fmt.Errorf("application: error presentation port is required")
	}
	if assembler.ports.ApprovalFactory == nil {
		return nil, fmt.Errorf("application: approval broker factory is required")
	}
	if assembler.ports.CommandRegistry == nil {
		return nil, fmt.Errorf("application: command registry factory is required")
	}
	if assembler.ports.InputRouter == nil {
		return nil, fmt.Errorf("application: input router factory is required")
	}
	if assembler.ports.RoleSessions == nil {
		return nil, fmt.Errorf("application: role sessions factory is required")
	}
	if assembler.ports.TeamworkBoardReader == nil {
		return nil, fmt.Errorf("application: teamwork board reader factory is required")
	}
	if assembler.ports.HostSessionForToolCall == nil {
		return nil, fmt.Errorf("application: host session reader is required")
	}
	if assembler.ports.ReviewProcessor == nil {
		return nil, fmt.Errorf("application: review processor factory is required")
	}
	if err := prompt.ValidateAssets(); err != nil {
		return nil, fmt.Errorf("application prompts: %w", err)
	}
	assembler.applyInfrastructureDefaults()
	historyWindowAssembler := assembler.ports.HistoryWindow

	promptStack := prompt.NewPromptStack()
	kernel := state.New(assembler.deps)
	sessionDomain := session.NewDomain()
	svcState := &serviceState{
		Core:               kernel,
		commands:           assembler.ports.CommandRegistry(),
		promptRuntimeState: promptRuntimeState{promptStack: promptStack},
		sessions:           sessionDomain,
		taskStates:         assembler.ports.TaskStates,
	}
	service := &Service{serviceState: svcState}
	service.components.draftSnapshots = applicationexecution.NewDraftCursorRuntime()
	service.components.contextCompactionGate = context_runtime.NewCompactionGate(context_runtime.CompactionGateDeps{
		Core: kernel,
		DeferredSubmit: func(ctx context.Context, sessionID, text string) error {
			return service.components.conversationTurn.submission.SubmitFor(ctx, sessionID, text)
		},
	})
	service.assembleExecutionApplication(assembler.ports.TeamworkBoardReader(service.Deps.Runtime))
	service.assembleAdminApplication(assembler.ports.AccountWindow)
	service.assembleSessionSSHApplication()
	service.assembleRoleApplication()
	service.assembleSchedulerApplications()
	service.assembleRuntimeApplication()
	service.assembleReviewApplication(assembler.ports.ReviewProcessor)
	service.assembleLifecycleApplication()
	service.assembleHistorySearchApplication()
	service.assembleCompletionApplication()
	service.assembleReferenceApplication()
	service.assembleSessionMetaApplication()
	service.assembleProjectBoardQuery()
	service.assembleSessionReleaseApplication()
	service.assembleContextCompactionApplication()
	service.assembleFaultGuardApplication()
	service.assemblePerfStatsApplication()
	service.assembleAsyncCompletionApplication()
	service.assembleSessionReadApplications(historyWindowAssembler)
	service.components.residency = assembler.ports.Residency
	service.components.conversationStreams = assembler.ports.ConversationStream
	service.assembleConversationSessionApplication(assembler.ports.SessionRecords)
	service.components.errorPresentation = assembler.ports.ErrorPresentation
	service.components.roleSessions = assembler.ports.RoleSessions(assembler.deps.Sessions)
	service.components.conversationTurnState = newConversationTurnState()
	service.assembleConversationQueueApplication()
	sessionRestore := service.assembleSessionRestoreComponents()
	service.assembleSessionUseCaseApplications(sessionRestore)
	service.assembleInteractionApplication()
	service.assembleForkApplication()
	service.assembleSessionDraftComponents()
	service.assembleSubmitApplication()
	sessionCold := service.assembleSessionColdComponents()
	service.assembleEditForkComponents()
	// 两条独立拉条（思考强度 / 循环次数）的状态与判据归位 kernel/limit.Knobs（M5-R-limitb），
	// 宿主就是本 Service：视图锁、快照写面、引擎与档位读数经适配注入。
	service.assembleKnobs()
	service.assemblePolicySwitchApplication(assembler.ports.SkillActivation)
	// 项目看板订阅口槽位在装配期建好（M3）：写路径"判 nil 才是漏锁的老毛病"，
	// 槽位自己持有锁，注入方（wiring/bootstrap / 测试）随时可 Store。
	service.components.projectBoard = &componentgraph.ProjectBoardSinkPort{}
	// Tool-record state and its optional ports are one extracted application
	// object. Host callbacks keep draft/view policy inside core assembly.
	service.toolRecords = applicationtoolrecord.New(applicationtoolrecord.Deps{
		SaveEnabled: func(enabled bool) error {
			if service.Deps.ToolRecordStore == nil {
				return nil
			}
			return service.Deps.ToolRecordStore.SaveToolRecordEnabled(enabled)
		},
		WritableSession: func(sessionID string) bool {
			if service == nil || service.Core == nil {
				return true
			}
			service.ViewMu.RLock()
			defer service.ViewMu.RUnlock()
			return !service.draftTargetLocked().Matches(sessionID)
		},
		ViewSessionID: service.currentViewSessionID,
	})
	service.assembleRoleActivityApplication()
	service.effortManager = prompt.NewEffortManager(promptStack, service.Deps.Engine)
	// 两条独立拉条的进程级读数在装配期播种成默认档（high）派生值：否则首个快照里
	// reasoning_effort / loop_limit 是空/0，前端两条拉条会显示成 Low / 1，与引擎
	// 实际生效的 high（384）不一致。
	service.knobs.SeedReadings(
		prompt.ReasoningEffortFor(service.effortManager.Current()),
		prompt.MaxLoops(service.effortManager.Current()),
	)
	// 进程级 fullAccess 默认在装配期捕获一次（配置/初始引擎门值），会话
	// 未选择时回退该默认，而不是读取其它会话遗留的引擎门状态（G4）。
	if service.Deps.Runtime != nil {
		service.FullAccessDefault = service.Deps.Runtime.FullAccess()
		// 进程级权限档位默认同样在装配期捕获一次（配置/初始引擎门值），会话
		// 未选择时回退该默认（G4）。
		service.PermissionTierDefault = service.Deps.Runtime.PermissionTier()
	}
	service.components.tasks = task_context.NewCoordinator(task_context.Deps{
		Core: kernel,
		Prompt: taskPromptPort{
			promptStack: promptStack, effortManager: service.effortManager,
		},
		Limits: applicationpolicy.Get,
		IsInternalContent: func(content string) bool {
			return context_runtime.IsInternalContent(content)
		},
		IsOversizedToolResult:      context_runtime.IsOversizedToolResult,
		OversizedToolResultWarning: context_runtime.OversizedToolResultWarning,
		PresentToolError:           service.components.errorPresentation.PresentToolError,
		QueuedInputRefs: func(sessionID string) []string {
			// F-3b：按会话取排队输入引用（不读视图 Snapshot；unit 自锁）。
			unit := service.sessions.Unit(sessionID)
			if unit == nil {
				return nil
			}
			return queuedInputRefs(service.components.conversationTurnState.QueuedRequests(unit.PendingRequests()))
		},
		CurrentSessionID: func() string {
			return service.sessions.ActiveID()
		},
		AsyncPending: func(sessionID string) int {
			if service == nil || service.Deps.Runtime == nil {
				return 0
			}
			return service.Deps.Runtime.AsyncPendingFor(sessionID)
		},
	})
	service.assembleTerminalHandlerApplication()
	// The composition root supplies the optional Goal store and board-archive
	// adapters. Absence keeps the in-memory fallback.
	service.components.goal = assembler.ports.Goal
	if service.components.goal == nil {
		service.components.goal = applicationgoal.NewCoordinator(applicationgoal.CoordinatorDeps{})
	}
	service.assembleGoalApplication(assembler.ports.HostSessionForToolCall)
	service.components.prompts = prompt.NewCoordinator(prompt.CoordinatorDeps{
		Core:          kernel,
		PromptStack:   promptStack,
		EffortManager: service.effortManager,
		Tasks:         service.components.tasks,
		// 技能目录的激活纪律句要引用应用侧 Skill 前缀：从 sigil 表注入，
		// 避免提示文案与前缀契约漂移（见 prompt_layer.Deps.SkillSigil）。
		SkillSigil: applicationinput.SigilSkill,
		// 环境段来自组合根（执行面的实际事实：这台机器上 bash 工具落到哪个壳）。
		Environment: assembler.deps.EnvironmentSection,
	})
	service.components.history = context_runtime.NewEngineHistoryCoordinator(kernel)
	service.components.sessions = session_runtime.NewCoordinator(session_runtime.Deps{
		Core:  kernel,
		Tasks: service.components.tasks,
		Closed: func() bool {
			return service.closed
		},
		TranscriptTailBudget: applicationwindow.RetainedReadTailBudget,
		IsInternalContent: func(content string) bool {
			return context_runtime.IsInternalContent(content)
		},
		TailHistory:                task_context.TranscriptTailHistory,
		OversizedToolResultWarning: context_runtime.OversizedToolResultWarning,
		ContentReferenceWarning:    context_runtime.ContentReferenceWarning,
		Limits:                     applicationpolicy.Get,
		DisplayUserInput:           DisplayUserInput,
	})
	service.components.view = view_state.NewCoordinator(view_state.Deps{
		Core: kernel, Units: sessionDomain,
		CurrentEffort:          service.effortForSession,
		CurrentReasoningEffort: service.knobs.ReasoningEfforts,
		CurrentLoopLimit:       service.knobs.LoopLimit,
		CurrentFullAccess:      service.fullAccessForSession,
		CurrentPermissionTier:  service.permissionTierForSession,
		// 「工具名 → 权限组」目录（runtime 快照 tool_permission_groups 的数据源，
		// 前端工具图标判定唯一数据面）：判据唯一在权限路由组表，经
		// contract.ToolPermissionGroupsFor 注入，本包不复制判据；未装配引擎时
		// 为 nil，投影目录缺省、前端整块回退默认图标。
		ToolPermissionGroups: func() map[string]string { return service.toolPermissionGroups() },
		CurrentSessionID: func() string {
			return service.sessions.ActiveID()
		},
		Tasks: service.components.tasks,
		DraftView: func() (string, string) {
			if service.draft == nil {
				return "", ""
			}
			workspaceID := ""
			if service.draft.Workspace != nil {
				workspaceID = service.draft.Workspace.ID
			}
			return service.draft.ID, workspaceID
		},
		TitleForSession: func(sessionID string) string {
			return service.components.sessions.CatalogSessionTitle(sessionID).Value
		},
		Goals: goalGovernanceViewPort{service: service},
		// 团队看板读面（计划 + 作业行 + 审计流水）：与 Goals 同构——Deps 收窄成
		// 「会话 → 只读投影」，转发与缓存的责任留给桥（未装配 teamwork 时
		// TeamworkBoardViewFor 走类型断言失败分支返回 nil）。
		Teamwork: teamworkBoardViewPort{service: service},
		// 上下文分段占用读面（四区 + 工具 schema + board 粗估）：owner 是
		// context 域协调器；本服务构造顺序 view 先于 context，端口取值延迟到
		// 投影收集时（与 Goals/Teamwork 同一懒取姿势）。
		ContextUsage: contextUsageViewPort{service: service},
		// 被动压缩兑换时延读面（进程级样本环；与 ContextUsage 同一懒取姿势）。
		CompactionLatency: contextUsageViewPort{service: service},
		RefreshWorkTableLocked: func(tasks []dto.TaskRecord, asyncRuns []dto.AsyncRunRecord) {
			if runtime := service.components.workTableRuntime; runtime != nil {
				runtime.RefreshLocked(tasks, asyncRuns)
			}
		},
		Limits: func() dto.ViewLimits { return applicationpolicy.Get().ViewLimits() }, InputSuggestions: func() []dto.Suggestion { return service.components.completionApplication.Catalog() },
	})
	service.components.sessions.BindView(service.components.view)
	service.components.conversationStreamRuntime = applicationconversation.NewStreamRuntime(applicationconversation.StreamRuntimeDeps{
		Core:                kernel,
		Units:               sessionDomain,
		View:                service.components.view,
		Streams:             service.components.conversationStreams,
		SessionIDForRequest: service.components.tasks.SessionIDForRequest,
		RoleRoundFor:        service.components.tasks.RoleRoundFor,
		EngineHistory:       service.engineHistoryFor,
		TakeServedRoute: func(sessionID string) (dto.ServedRoute, bool) {
			if service.Deps.Runtime == nil {
				return dto.ServedRoute{}, false
			}
			return service.Deps.Runtime.TakeServedRoute(sessionID)
		},
		StampServedRoute: func(sessionID, requestID, role, model, provider string) {
			_ = service.components.tasks.StampAssistantRouteFor(sessionID, requestID, role, model, provider)
		},
		PublishSessionEvent: service.publishSessionEvent,
	})
	service.components.residencyRuntime = applicationsessionresidency.NewRuntime(applicationsessionresidency.RuntimeDeps{
		Core:                 kernel,
		Units:                sessionDomain,
		View:                 service.components.view,
		Port:                 service.components.residency,
		ResidentSessionLimit: func() int { return applicationpolicy.Get().ResidentSessionLimit },
		LoadedContentLimit:   func() int { return applicationpolicy.Get().LoadedContentLimit },
		ReleaseWindow:        func() int { return applicationpolicy.Get().ReleaseWindow() },
		FlushSession: func(sessionID string) error {
			return service.components.sessions.PersistCurrentSession(service.components.sessions.LocateSession(sessionID), sessionID)
		},
		ReleaseResident: func(sessionID string) error {
			return service.components.sessionReleaseApplication.Release(sessionID, applicationsession.ReleaseIdle)
		},
		RequestCatalogRefresh: func() { _ = service.components.sessions.RequestCatalogRefresh() },
		ReloadContent: func(sessionID string) error {
			return service.components.sessionHistoryRuntime.ReloadContent(sessionID, historyWindowAssembler)
		},
	})
	service.assembleFrontendSnapshotApplication()
	// 工作区用例（plan §2.4）：创建/绑定/解绑与当前工作区读面归位
	// application/workspace/switch；视图投影写面仍由本 Service 持有，经窄 Host 注入。
	service.components.workspace = switchworkspace.New(switchworkspace.Deps{
		Store:    service.Deps.Workspace,
		Sessions: service.Deps.Sessions,
		Runtime:  service.Deps.Runtime,
		Engine:   service.Deps.Engine,
		View:     workspaceHost{service: service},
		Prompt:   func() string { return service.promptStack.Render() },
		PerSessionExecution: func() bool {
			return service.perSessionExecution()
		},
		NewSessionID: func(prefix string) string {
			return service.newGeneratedSessionID(prefix)
		},
		AttachSessionContext: func(workspaceID, sessionID string) error {
			return service.components.sessionHistoryRuntime.AttachSessionContextFor(workspaceID, sessionID)
		},
		RefreshWorkTable: func() {
			service.components.workTableRuntime.RefreshFromSources()
		},
		WorkspaceIDForSession: func(sessionID string) string {
			return service.components.sessions.LocateSession(sessionID).WorkspaceID
		},
		ChatRunningError: ErrChatRunning,
	})
	service.assembleWorkspaceApplication()
	service.components.sessionHistoryRuntime = applicationsessionhistory.NewRuntime(applicationsessionhistory.RuntimeDeps{
		Core:                kernel,
		Deps:                service.Deps,
		ConversationStreams: service.components.conversationStreams,
		Workspace:           service.components.workspace,
		Residency:           service.components.residencyRuntime,
		Sessions:            service.components.sessions,
		View:                service.components.view,
		ColdRead:            sessionCold.read,
		ColdHistory:         sessionCold.history,
		ColdRestore:         sessionCold.restore,
		ColdWorkspace:       sessionCold.workspace,
		ColdActivation:      sessionCold.activation,
		ColdTask:            sessionCold.task,
		ColdView:            sessionCold.view,
		ColdPublish:         sessionCold.publish,
		ColdCommit:          sessionCold.commit,
		RestoreRecovery:     sessionRestore.recovery,
		RestoringShell:      sessionRestore.shell,
		Closed:              func() bool { return service.closed },
		SessionUnit:         service.sessionUnitLocked,
		PublishEvent:        service.publishSessionEvent,
		StoredTier:          service.readStoredPermissionTier,
		DisplayInput:        DisplayUserInput,
		ResetTurnState: func(unit *session.SessionUnit) {
			service.components.conversationTurnState.ResetLocked(unit)
		},
		AttachHost: applicationsessionhistory.AttachHostDeps{
			LookupSessionUnit: func(sessionID string) *session.SessionUnit {
				return service.sessions.Unit(sessionID)
			},
			SetActive:                 service.sessions.SetActive,
			BindProjectRootIfSafe:     service.bindProjectRootIfSafe,
			SetWorkspaceWriteScope:    service.setWorkspaceWriteScope,
			ApplyStoredPermissionTier: service.applyStoredPermissionTier,
			VisibleTask:               service.components.tasks.VisibleTaskStateFor,
			ActivePlan: func(sessionID string) *model.PlanState {
				return task_context.ActivePlanFromStack(
					service.components.tasks.PlanStackFor(sessionID),
					service.components.tasks.ActivePlanIDFor(sessionID),
				)
			},
			MirrorPlan: func(sessionID string, plan *model.PlanState) {
				service.components.sessionHistoryRuntime.MirrorPlanWithFallbackLocked(sessionID, func() *model.PlanState { return plan })
			},
			MirrorApprovals: func(sessionID string) {
				service.components.interactions.observe.MirrorLocked(sessionID)
			},
			ApplyWorkspace: func(_ *model.WorkspaceInfo, projection switchworkspace.Projection) {
				service.applyWorkspaceProjectionLocked(projection)
			},
			SystemPrompt:       service.components.prompts.SystemPromptForActiveTaskLocked,
			WriteSessionPrompt: service.writeSessionSystemPrompt,
			WriteGlobalPrompt: func(prompt string) {
				service.Deps.Engine.SetSystemPrompt(prompt)
			},
			PromptRoutesBySession: service.promptRoutesBySession(),
			PublishSnapshot: func(sessionID string, revision uint64) {
				service.publishSessionEvent(EventSnapshotChanged, revision, "", sessionID, nil)
			},
			PublishRuntimeProjections: service.publishRuntimeProjections,
			RefreshCatalog: func() {
				service.components.sessions.RequestCatalogRefresh()
			},
		},
		PlanProjection: task_context.NewPlanProjection(task_context.PlanProjectionDeps{
			CurrentSessionID: func() string { return service.Core.Snapshot.Session.ID },
			CurrentPlan:      func() *model.PlanState { return service.Core.Snapshot.Runtime.Plan },
			Fallback: func(sessionID string) *model.PlanState {
				return task_context.ActivePlanFromStack(
					service.components.tasks.PlanStackFor(sessionID),
					service.components.tasks.ActivePlanIDFor(sessionID),
				)
			},
			ProjectionFor:  service.components.tasks.PlanProjectionFor,
			ProjectionCopy: service.components.tasks.PlanProjectionCopy,
			Ensure:         service.components.tasks.EnsurePlanProjection,
			Mirror: func(plan *model.PlanState) {
				service.Core.Snapshot.Runtime.Plan = plan
			},
		}),
	})
	service.components.sessionForkRuntime = applicationsessionfork.NewRuntime(applicationsessionfork.RuntimeDeps{
		Core:                kernel,
		Deps:                service.Deps,
		SessionsRuntime:     service.components.sessions,
		Tasks:               service.components.tasks,
		Sessions:            sessionDomain,
		Closed:              func() bool { return service.closed },
		Draining:            func() bool { return service.draining },
		PerSessionExecution: service.perSessionExecution,
		NewSessionID:        service.newGeneratedSessionID,
		SetWorkspaceScope:   service.setWorkspaceWriteScope,
		ErrDraining:         ErrApplicationDraining,
		ErrRunning:          ErrChatRunning,
	})
	// 索引面（压缩帧进会话压缩栈）是**窄可选**能力：Runtime 实现了
	// context_runtime.CompactionIndexPort 才注入。不塞进 contract.RuntimePort，
	// 也不必让每个 fake/harness 长出空方法——探测失败的正确行为本来就是"不索引"，
	// 压缩照常成立（见 context_runtime.CompactionIndexPort 的注释）。
	var compactionIndex context_runtime.CompactionIndexPort
	if provider, ok := assembler.deps.Runtime.(context_runtime.CompactionIndexPort); ok {
		compactionIndex = provider
	}
	service.components.context = context_runtime.NewEngineCoordinator(context_runtime.EngineDeps{
		Core:     kernel,
		Tasks:    service.components.tasks,
		Sessions: service.components.sessions,
		Prompts:  service.components.prompts,
		View:     service.components.view,
		History:  service.components.history,
		WorkTableTraceBlock: func(sessionID string) string {
			if runtime := service.components.workTableRuntime; runtime != nil {
				return runtime.TraceBlockFor(sessionID)
			}
			return ""
		},
		EnvironmentTraceBlock: func(sessionID string) string {
			return prompt.EnvironmentTraceBlockFor(prompt.EnvironmentTraceDeps{
				ProjectEnvironments: service.components.sessionSSHApplication.ProjectEnvironments,
				CurrentEnvironment: func(sessionID string) (string, error) {
					state, err := service.components.sessionSSHApplication.State(context.Background(), sessionID)
					return state.CurrentEnv, err
				},
				ProjectRoot: func(sessionID string) string {
					if service.Deps.Workspace == nil {
						return ""
					}
					workspace, _ := service.Deps.Workspace.SessionWorkspace(sessionID)
					return workspace.RootPath
				},
			}, sessionID)
		},
		// board 粗估的行集来源（usage_view.go；nil 安全——运行面未装配时
		// board 段诚实缺席）。
		Boards: func(sessionID string) []model.BoardSnapshot {
			if runtime := service.components.workTableRuntime; runtime != nil {
				return runtime.BoardsSnapshot(sessionID)
			}
			return nil
		},
		CompactionIndex: compactionIndex,
		// 异步压缩制备与显式压缩的互斥端口（CompactionGatePort）：gate 实例
		// 已在上方构造（显式路径共用同一实例）。nil = 未装配时 kernel 侧异步
		// 压缩整条通道不启用。
		CompactionGate: service.components.contextCompactionGate,
	})
	service.components.providerRecovery = context_runtime.NewRecovery(context_runtime.RecoveryDeps{
		Core:                kernel,
		Tasks:               service.components.tasks,
		View:                service.components.view,
		Context:             service.components.context,
		EngineHistory:       service.engineHistoryFor,
		ReplaceHistory:      service.replaceEngineHistory,
		ChatStream:          service.chatStream,
		PublishSessionEvent: service.publishSessionEvent,
	})
	service.assembleConversationTurnComponents()
	service.components.subagent = subagentview.NewCoordinator(subagentview.Deps{
		Core:   kernel,
		View:   service.components.view,
		Limits: func() dto.ViewLimits { return applicationpolicy.Get().ViewLimits() },
		// 工具记录走 toolrecord 唯一判据并先进入执行单元暂存；core 只注入单元键折算与主侧合并。
		RecordToolOutcome: func(ownerSessionID string, event dto.SubagentToolEvent) {
			service.toolRecords.StageSubagentEvent(ownerSessionID, event)
		},
		// 节点收口（终态）：把暂存一次性提交给主会话累计（同步、返回即入账）。
		CommitToolRecord: func(ownerSessionID, nodeID string) {
			service.toolRecords.CloseSubagentUnit(ownerSessionID, nodeID)
		},
		// 后台作业行（工作表格 `async:<句柄>`）的详情数据面：投影来自执行域只读
		// 快照，输出正文来自执行域的有界尾部读口（两者都不经详情层算）。
		AsyncRuns: func() []dto.AsyncRunRecord {
			if service.Deps.Runtime == nil {
				return nil
			}
			return service.Deps.Runtime.AsyncRunsSnapshot()
		},
		AsyncOutputTail: func(handle string, maxBytes int) dto.AsyncOutputTail {
			if service.Deps.Runtime == nil {
				return dto.AsyncOutputTail{}
			}
			return service.Deps.Runtime.AsyncOutputTail(handle, maxBytes)
		},
	})
	service.assembleSubagentApplication()
	service.components.input = assembler.ports.InputRouter(contract.InputRouteHandlers{
		Command: service.submitCommand,
		Plugin:  service.submitPluginSwitch,
		Skill:   service.submitSkill,
		Conversation: func(ctx context.Context, input string) error {
			service.prepareCompletedTaskBoundary()
			return service.components.conversationTurn.submission.Submit(ctx, input)
		},
	})
	service.assembleSubmissionApplication()
	// WorkTable runtime owns source synchronization, lifecycle consumers and
	// latest-wins publication. Core only supplies the host state and narrow
	// callbacks.
	service.components.workTableRuntime = applicationtable.NewRuntime(applicationtable.RuntimeDeps{
		Core:   kernel,
		Tasks:  service.components.tasks,
		View:   service.components.view,
		Limits: workTableBounds,
		CloseTerminalSubagentToolRecords: func(nodes []dto.SubAgentTreeNode) {
			service.toolRecords.CloseTerminalSubagents(nodes)
		},
		SubAgentTree: func() []dto.SubAgentTreeNode {
			service.ViewMu.RLock()
			tree := worktable.CloneSubAgentTreeForSync(service.Core.Snapshot.Runtime.SubAgentTree)
			service.ViewMu.RUnlock()
			return tree
		},
		PublishBoardChanged: func(revision uint64, change model.BoardChanged) {
			service.publishSessionEvent(EventBoardChanged, revision, change.BatchID, change.SessionID, change)
		},
		PublishSessionEvent: service.publishSessionEvent,
		PersistTaskState: func(ctx context.Context, sessionID string, records []dto.TaskRecord, persistedSeq uint64) error {
			return applicationexecution.PersistTaskState(ctx, service.serviceState.taskStates, sessionID, records, persistedSeq)
		},
		HandleLifecycleFault: func(recovered any) {
			service.components.faultGuardApplication.HandleLifecycleFault(recovered)
		},
		TriggerAsync: func(triggered map[string]struct{}) int {
			return service.components.asyncCompletionApplication.TriggerAsyncCompletions(triggered)
		},
		TriggerTeamwork: func(triggered map[string]struct{}) int {
			return service.components.asyncCompletionApplication.TriggerTeamworkJobCompletions(triggered)
		},
		AsyncTriggerEnabled: func() bool {
			return applicationpolicy.Get().AsyncExec.TriggerConversation
		},
		RuntimeSnapshot: func() model.RuntimeState {
			return viewSnapshot(service.components.frontendSnapshot).Runtime
		},
		Continuation: service.continuationGate(),
	})
	service.components.workTableRuntime.StartLifecycleConsumers()
	service.Deps.Runtime.SetSubagentPolicy(service.effortManager.SubagentPolicy())
	service.idle = closedSignal()
	initialSessionID := strings.TrimSpace(assembler.ports.InitialSessionID)
	explicitInitial := initialSessionID != ""
	if initialSessionID == "" {
		initialSessionID = service.Deps.Engine.SessionID()
	}
	initialDraft := initialSessionID == ""
	if explicitInitial {
		initialDraft = assembler.ports.InitialDraft
	}
	if initialDraft {
		if !explicitInitial {
			initialSessionID = service.newDraftSessionIDLocked()
		}
		now := time.Now()
		service.draft = &session.DraftSlot{ID: initialSessionID, CreatedAt: now, UpdatedAt: now}
	}
	initialSession := model.SessionState{ID: initialSessionID, Draft: initialDraft}
	if initialDraft {
		initialSession.Name = draftSessionName
	}
	service.Core.Snapshot = model.Snapshot{
		ProtocolVersion:    ProtocolVersion,
		Session:            initialSession,
		Runtime:            model.RuntimeState{Model: service.Deps.Runtime.Model(), Effort: service.effortManager.Current(), ReasoningEffort: prompt.ReasoningEffortFor(service.effortManager.Current()), LoopLimit: prompt.MaxLoops(service.effortManager.Current())},
		Capabilities:       model.Capabilities{SessionResume: true},
		ConversationWindow: applicationpolicy.Get().HistoryWindow,
	}
	service.sessions.SetActive(initialSessionID)
	service.sessionUnitLocked(initialSessionID)
	service.mirrorActiveChatLocked()
	service.components.tasks.ImportEngineHistoryAsTranscriptLocked(service.Deps.Engine.History())
	// 需求变更（P1-1）：冷启动读回视图会话的权限档位。必须在运行时投影之前——
	// 投影按会话读档位，恢复晚了首个快照会显示进程默认档位（重启即"丢设置"的观感）。
	service.restorePermissionTierFor(service.currentViewSessionID())
	// 会话加载处恢复"会话自持角色"（权责表 root 主体的主体名；与 gui/bridge.go 的
	// sessionSelfRole 同值）的权限向量：**登记优先，缺失按五级链路解析**
	//（user_allow > agent_dispatch > session_default > global_default）。
	// 不写回盘、不缓存第二份向量（事实源在存储层的登记格，判据在 dto），因此这次调用
	// 的作用是"装配缺口与坏配置在加载时暴露 + 把该会话的登记格热起来"；未装配登记能力的
	// 宿主（CLI / 测试假实现 / headless）不因此启动失败，只有显式读面才报
	// ErrRolePermissionsUnavailable。
	_, _ = service.components.roleApplication.RestoreRolePermissions(service.currentViewSessionID(), []string{"root"})
	// 角色账号与权限同属项目级默认；恢复失败不回滚会话打开（此时还没有回合）。
	_ = service.components.roleApplication.RestoreRoleAccounts(service.currentViewSessionID())
	if err := service.registerBuiltinCommands(); err != nil {
		return nil, err
	}
	service.components.view.ApplyRuntimeProjectionLocked(service.components.view.CollectRuntimeProjection(context.Background()))
	service.restoreInitialWorkspace()
	service.components.prompts.BuildSystemPrompt()
	service.Core.Snapshot.Revision = 1
	service.Approval.SetObserver(service.components.interactions.observe.Observe)
	service.components.sessions.StartCatalogRefresh()
	service.publishRuntimeProjections()
	return service, nil
}

func validateDependencies(deps contract.Dependencies) error {
	checks := []struct {
		name       string
		dependency any
	}{
		{name: "engine", dependency: deps.Engine},
		{name: "runtime", dependency: deps.Runtime},
		{name: "plugins", dependency: deps.Plugins},
		{name: "skills", dependency: deps.Skills},
		{name: "sessions", dependency: deps.Sessions},
	}
	for _, check := range checks {
		if check.dependency == nil {
			return fmt.Errorf("application dependency %s is required", check.name)
		}
	}
	return nil
}

func (assembler *serviceAssembler) applyInfrastructureDefaults() {
	if assembler.deps.Events == nil {
		assembler.deps.Events = event.NewEventHub()
	}
	if assembler.deps.Approval == nil {
		assembler.deps.Approval = assembler.ports.ApprovalFactory(assembler.deps.Events)
	}
}

func (service *Service) restoreInitialWorkspace() {
	if service.Deps.Workspace == nil {
		return
	}
	workspaceProjection := service.components.workspace.Projection()
	service.applyWorkspaceProjectionLocked(workspaceProjection)
	workspace, ok := service.Deps.Workspace.SessionWorkspace(service.Core.Snapshot.Session.ID)
	if !ok {
		return
	}
	if err := service.Deps.Runtime.BindProjectRoot(workspace.RootPath); err != nil {
		return
	}
	service.Deps.Sessions.SetWorkspace(workspace.ID)
	service.Core.Snapshot.CurrentWorkspace = &workspace
}
