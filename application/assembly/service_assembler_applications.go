package assembly

import (
	"context"
	"errors"

	applicationconversation "github.com/RedHuang-0622/seelex/application/conversation"
	conversationsearch "github.com/RedHuang-0622/seelex/application/conversation/search"
	"github.com/RedHuang-0622/seelex/application/event"
	applicationexecution "github.com/RedHuang-0622/seelex/application/execution"
	task_context "github.com/RedHuang-0622/seelex/application/execution/taskcontext"
	applicationgoal "github.com/RedHuang-0622/seelex/application/goal"
	applicationinput "github.com/RedHuang-0622/seelex/application/input"
	applicationlifecycle "github.com/RedHuang-0622/seelex/application/lifecycle"
	applicationobservability "github.com/RedHuang-0622/seelex/application/observability"
	applicationpolicy "github.com/RedHuang-0622/seelex/application/policy"
	"github.com/RedHuang-0622/seelex/application/prompt"
	applicationreview "github.com/RedHuang-0622/seelex/application/review"
	applicationsession "github.com/RedHuang-0622/seelex/application/session"
	sessionstate "github.com/RedHuang-0622/seelex/application/session/state"
	view_state "github.com/RedHuang-0622/seelex/application/session/viewstate"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/board"
	switching "github.com/RedHuang-0622/seelex/kernel/sessionpolicy"
	worktable "github.com/RedHuang-0622/seelex/kernel/worktable"
)

var ErrRolePermissionsUnavailable = applicationpolicy.ErrRolePermissionsUnavailable

func (service *Service) assembleExecutionApplication(reader applicationexecution.BoardReader) {
	service.components.executionApplication = applicationexecution.NewWorkItem(applicationexecution.WorkItemDeps{
		Runtime:     service.Deps.Runtime,
		SessionLive: reader.SessionLiveFor, SessionPage: reader.SessionLivePageFor,
		RefreshTodo: func() {
			if service.components.workTableRuntime != nil {
				service.components.workTableRuntime.RefreshAfterTodoChange()
			}
		},
	})
}

func (service *Service) assembleRoleActivityApplication() {
	service.components.roleActivity = applicationexecution.NewRoleActivity(applicationexecution.RoleActivityDeps{
		RequestID: func() string {
			service.ViewMu.RLock()
			defer service.ViewMu.RUnlock()
			return service.Core.Snapshot.Chat.RequestID
		},
		EvidenceChars: func() int { return applicationpolicy.Get().EvidenceChars },
		Truncate:      worktable.TruncateWorkEvidence,
		Stage: func(ownerSessionID, unitID, name, status, errorText string) {
			service.toolRecords.StageStatus(ownerSessionID, unitID, name, status, errorText)
		},
		Publish: func(kind event.EventKind, revision uint64, requestID, sessionID string, payload any) {
			service.publishSessionEvent(kind, revision, requestID, sessionID, payload)
		},
		NoteDropped: func(reason string) {
			service.toolRecords.NoteDropped(reason)
		},
		StartedKind:   EventTeammateToolStarted,
		CompletedKind: EventTeammateToolCompleted,
	})
}

func (service *Service) assembleRoleApplication() {
	service.components.roleApplication = applicationpolicy.NewRoleApplication(applicationpolicy.Deps{
		RoleDefaults: func() applicationpolicy.RoleDefaultsPort {
			if service == nil || service.Deps.Sessions == nil {
				return nil
			}
			port, _ := service.Deps.Sessions.(applicationpolicy.RoleDefaultsPort)
			return port
		},
		Runtime: func() contract.AccountRoleSelectionPort {
			if service == nil || service.Deps.Runtime == nil {
				return nil
			}
			port, _ := service.Deps.Runtime.(contract.AccountRoleSelectionPort)
			return port
		},
	})
}

func (service *Service) assembleReviewApplication(newProcessor applicationreview.ProcessorFactory) {
	service.components.reviewApplication = applicationreview.New(applicationreview.Deps{
		WorkspaceFile: func() (contract.WorkspaceFilePort, string, error) {
			return service.components.workspace.FilePort()
		},
		SessionIDFromContext: task_context.SessionIDFromContext,
		ViewSessionID:        service.currentViewSessionID,
		SetReviewRequest: func(sessionID string, request *dto.ReviewRequest) uint64 {
			service.ViewMu.Lock()
			defer service.ViewMu.Unlock()
			service.components.view.SetReviewRequestForLocked(sessionID, request)
			return service.components.view.BumpLocked()
		},
		ClearReviewRequest: func(sessionID string) {
			service.ViewMu.Lock()
			defer service.ViewMu.Unlock()
			if service.components.view.ReviewRequestForLocked(sessionID) != nil {
				service.components.view.ClearReviewRequestForLocked(sessionID)
				service.components.view.BumpLocked()
			}
		},
		PublishSnapshotChanged: func(sessionID string, revision uint64) {
			service.publishSessionEvent(EventSnapshotChanged, revision, "", sessionID, nil)
		},
		NewProcessor: newProcessor,
	})
}

func (service *Service) assembleHistorySearchApplication() {
	service.components.historySearchApplication = conversationsearch.New(conversationsearch.Deps{
		Available: func() bool {
			return service != nil && service.Deps.Runtime != nil
		},
		Search: func(ctx context.Context, query string, limit int) (dto.SearchResult, error) {
			return service.Deps.Runtime.SearchHistory(ctx, query, limit)
		},
	})
}

func (service *Service) assembleProjectBoardQuery() {
	service.components.projectBoardQuery = applicationexecution.NewProjectBoard(applicationexecution.ProjectBoardDeps{
		WorkTableInputs: func(sessionID string) (*model.PlanState, []dto.TaskRecord, []dto.AsyncRunRecord) {
			service.ViewMu.RLock()
			viewSessionID := service.Core.Snapshot.Session.ID
			plan := service.components.workTableRuntime.SessionActivePlanLocked(sessionID)
			service.ViewMu.RUnlock()
			var records []dto.TaskRecord
			if service.Deps.Runtime != nil {
				records = service.Deps.Runtime.TaskSnapshotFor(view_state.TaskScope(sessionID, viewSessionID))
			}
			return plan, records, service.components.workTableRuntime.AsyncRuns()
		},
		WorkTableLimits: workTableBounds,
		ProjectRoot: func(sessionID string) string {
			return service.components.sessionQuery.ProjectRootFor(sessionID)
		},
		Milestones: func(sessionID string) []dto.SessionMilestone {
			if service.Deps.Runtime == nil || sessionID == "" {
				return nil
			}
			source, ok := service.Deps.Runtime.(board.MilestoneSource)
			if !ok {
				return nil
			}
			milestones, ok := source.SessionMilestonesFor(sessionID)
			if !ok {
				return nil
			}
			return milestones
		},
	})
}

func (service *Service) assemblePerfStatsApplication() {
	service.components.perfStatsApplication = applicationobservability.NewPerfApplication(applicationobservability.PerfDeps{
		LockView:   service.ViewMu.RLock,
		UnlockView: service.ViewMu.RUnlock,
		Snapshot: func() model.Snapshot {
			return service.Core.Snapshot
		},
		HistoryWindow: func() int {
			return applicationpolicy.Get().HistoryWindow
		},
		ToolResultRefs: func() []model.ToolResultRef {
			return service.components.tasks.ToolResultRefs()
		},
	})
}

func (service *Service) assembleConversationQueueApplication() {
	service.components.conversationQueue = applicationconversation.NewQueue(applicationconversation.QueueDeps{
		ViewMu: &service.ViewMu,
		Lifecycle: func() (bool, bool) {
			return service.closed, service.draining
		},
		ResolveUnit: func(sessionID string) (string, applicationconversation.QueueUnit, error) {
			return applicationconversation.ResolveQueueEditTarget(sessionID, service.Core.Snapshot.Session.ID, service.sessions.Unit)
		},
		ResolveCommitTarget: func(sessionID string) (string, applicationconversation.QueueUnit, error) {
			return applicationconversation.ResolveQueueCommitTarget(sessionID, service.sessions.Unit)
		},
		IsActive: service.isActiveSessionLocked,
		MirrorChatState: func(sessionID string, chat model.ChatState) {
			service.components.view.SetSessionChatLockedFor(sessionID, chat)
		},
		BumpRevision: func() uint64 {
			return service.components.view.BumpLocked()
		},
		PublishSnapshot: func(revision uint64, sessionID string) {
			service.publishSessionEvent(EventSnapshotChanged, revision, "", sessionID, nil)
		},
		PublishChatState: service.publishChatStateFor,
		WakeIdle:         service.wakeIdleQueuedSession,
		DurableEnqueue: func(sessionID, input string, clientMsgIDs []string) error {
			return service.components.sessions.QueueEnqueueInput(service.components.sessions.LocateSession(sessionID), sessionID, input, clientMsgIDs)
		},
		DurableRecall: func(sessionID string, clientMsgIDs []string) error {
			return service.components.sessions.QueueRemoveInput(service.components.sessions.LocateSession(sessionID), sessionID, clientMsgIDs)
		},
		DurableReorder: func(sessionID string, orderedClientMsgIDs []string) error {
			return service.components.sessions.QueueReorderInput(service.components.sessions.LocateSession(sessionID), sessionID, orderedClientMsgIDs)
		},
		DurableEnqueueBatch: func(sessionID string, items []dto.QueueCommitItem) error {
			return service.components.sessions.QueueAppendBatchInput(service.components.sessions.LocateSession(sessionID), sessionID, items)
		},
		Debug:      runChatDebug,
		NewRequest: service.components.conversationTurnState.NewRequest,
		SessionUnit: func(sessionID string) applicationconversation.QueueUnit {
			return service.sessionUnitLocked(sessionID)
		},
		TurnState:     service.components.conversationTurnState,
		Requests:      service.components.conversationTurnState,
		DrainingError: ErrApplicationDraining,
	})
}

// wakeIdleQueuedSession 在空闲会话经 QueueCommit 入队后立刻提升就绪队列并起轮，
// 避免回合恰好在提交前结束导致就绪队列无人消费。复用 conversationTurn.process.PromoteLocked
// 作为唯一队列提升判据（AGENTS §8）。
func (service *Service) wakeIdleQueuedSession(sessionID string) {
	if service == nil || service.components.conversationTurn == nil {
		return
	}
	service.ViewMu.Lock()
	if service.closed || service.draining {
		service.ViewMu.Unlock()
		return
	}
	unit := service.sessions.Unit(sessionID)
	if unit == nil || unit.ChatState().Running || unit.QueueHeld() || len(unit.PendingRequests()) == 0 {
		service.ViewMu.Unlock()
		return
	}
	promotion := service.components.conversationTurn.process.PromoteLocked(sessionID, unit)
	if !promotion.Promoted {
		service.ViewMu.Unlock()
		return
	}
	active := service.isActiveSessionLocked(sessionID)
	userOrigin := model.MessageOriginOf(promotion.UserEvent)
	mainOrigin := applicationconversation.AssistantMessageOrigin(
		sessionID, promotion.RequestID, promotion.UserEvent, promotion.Request.SpeakerRoleName,
	)
	var user, assistant *model.Message
	if active {
		user = service.components.view.AppendMessageWithOriginLocked("user", promotion.Request.DisplayInput, nil, userOrigin)
		assistant = service.components.view.AppendMessageWithOriginLocked("assistant", "", nil, mainOrigin)
	} else {
		user = service.components.view.AppendMessageWithOriginLockedFor(sessionID, "user", promotion.Request.DisplayInput, nil, userOrigin)
		assistant = service.components.view.AppendMessageWithOriginLockedFor(sessionID, "assistant", "", nil, mainOrigin)
	}
	revision := uint64(0)
	if active {
		service.components.view.SetSessionChatLockedFor(sessionID, unit.ChatState())
		revision = service.components.view.BumpLocked()
	}
	service.ViewMu.Unlock()
	if len(promotion.Request.ClientMsgIDs) > 0 {
		_ = service.components.sessions.QueueMarkConsumedInput(
			service.components.sessions.LocateSession(sessionID),
			sessionID,
			promotion.RequestID,
			promotion.Request.ClientMsgIDs,
		)
	}
	if user != nil {
		service.publishSessionEvent(EventMessageAdded, revision, promotion.RequestID, sessionID, *user)
	}
	if assistant != nil {
		service.publishSessionEvent(EventMessageAdded, revision, promotion.RequestID, sessionID, *assistant)
	}
	service.publishSessionEvent(EventSnapshotChanged, revision, promotion.RequestID, sessionID, nil)
	service.publishChatStateFor(sessionID)
	go service.components.conversationTurn.runner.Run(promotion.Context, sessionID, promotion.RequestID, promotion.Request)
}

// assembleConversationStopApplication 装配急停用例：队列两阶段、暂停位与
// 进程内子会话暂停的判据都在 application/conversation（宿主只做会话解析与发布）。
func (service *Service) assembleConversationStopApplication() {
	service.components.conversationStop = applicationconversation.NewStop(applicationconversation.StopDeps{
		ViewMu: &service.ViewMu,
		Lifecycle: func() (bool, bool) {
			return service.closed, service.draining
		},
		SessionUnit: service.sessionUnitLocked,
		Queue:       service.components.conversationQueue,
		ChildSessions: func(sessionID string) []*sessionstate.SessionUnit {
			out := make([]*sessionstate.SessionUnit, 0, 4)
			for _, childID := range service.sessions.UnitIDs() {
				if child := service.sessions.Unit(childID); child != nil && child.ParentID == sessionID {
					out = append(out, child)
				}
			}
			return out
		},
		Debug: runChatDebug,
	})
}

func (service *Service) assembleConversationSessionApplication(sessionRecords applicationconversation.SessionRecordsPort) {
	var agents contract.AgentConversationPort
	if service.Deps.Runtime != nil {
		agents, _ = service.Deps.Runtime.(contract.AgentConversationPort)
	}
	service.components.conversationSession = applicationconversation.NewUnified(applicationconversation.UnifiedDeps{
		SnapshotOf: service.components.sessionQuery.SnapshotOf,
		Records:    sessionRecords,
		Agents:     agents,
		SubmitToSession: func(ctx context.Context, sessionID, text, clientMsgID string) (dto.ChatReceipt, error) {
			return service.components.submitApplication.SubmitToSessionWithReceipt(
				ctx, sessionID, text, clientMsgID,
			)
		},
		SnapshotUnavailable: ErrSessionSnapshotUnavailable,
	})
}

func (service *Service) assembleSubmissionApplication() {
	service.components.submission = applicationinput.NewSubmission(applicationinput.SubmissionDeps{
		Lifecycle: func() (bool, bool) {
			service.ViewMu.RLock()
			defer service.ViewMu.RUnlock()
			return service.closed, service.draining
		},
		ShutdownError: errors.New("application is shut down"),
		DrainingError: ErrApplicationDraining,
		Dispatch:      service.components.input.Dispatch,
	})
}

func (service *Service) assembleInteractionApplication() {
	resolve := applicationsession.NewInteraction(applicationsession.InteractionDeps{
		Current: func() *model.Interaction {
			service.ViewMu.RLock()
			defer service.ViewMu.RUnlock()
			return service.Core.Snapshot.Interaction
		},
		PendingApprovalSession: func(id string) (string, bool) {
			if service.Approval == nil {
				return "", false
			}
			return service.pendingApprovalSession(id)
		},
		ResolveApproval: func(id, optionID string) error {
			return service.Approval.Resolve(id, contract.ApprovalDecision{OptionID: optionID})
		},
		CloseInteraction: service.closeInteraction,
		ResumeSession:    service.components.sessionResume.Resume,
		AddNotice:        service.components.view.AddNotice,
		SelectAccount:    service.components.adminApplication.SelectAccount,
	})
	observe := applicationsession.NewInteractionObserver(applicationsession.InteractionObserverDeps{
		Lock:          &service.ViewMu,
		Snapshot:      &service.Core.Snapshot,
		ViewSessionID: service.currentViewSessionID,
		Unit: func(sessionID string) applicationsession.ApprovalUnit {
			return service.sessions.Unit(sessionID)
		},
		PendingBySession: func(sessionID string) []model.Interaction {
			if service.Approval == nil {
				return nil
			}
			return service.Approval.PendingBySession(sessionID)
		},
		BumpRevision: func() uint64 {
			return service.components.view.BumpLocked()
		},
		PublishEvent: func(kind event.EventKind, revision uint64, requestID, sessionID string, payload any) {
			service.publishSessionEvent(kind, revision, requestID, sessionID, payload)
		},
		PublishSessionStateChanged: service.publishSessionStateChanged,
	})
	service.components.interactions = &sessionInteractionComponents{
		resolve: resolve,
		observe: observe,
	}
}

func (service *Service) assembleForkApplication() {
	service.components.forkApplication = applicationsession.NewFork(applicationsession.ForkDeps{
		TransitionForKey: service.transitionForKey,
		ForkLocked: func(parentID string, request model.ForkRequest) (string, error) {
			return service.components.sessionForkRuntime.ForkSessionLocked(parentID, request)
		},
		LatestForkCut: func(parentID string) (uint64, error) {
			location := service.components.sessions.LocateSession(parentID)
			return service.components.sessions.LatestForkCut(location, parentID)
		},
		Resume: service.components.sessionResume.Resume,
	})
}

func (service *Service) assembleSubmitApplication() {
	service.components.submitApplication = applicationsession.NewSubmit(applicationsession.SubmitDeps{
		Materialize:   service.components.sessionDrafts.submission.Materialize,
		IsDraftTarget: service.isUnmaterializedDraftTarget,
		Loaded: func(sessionID string) (bool, bool) {
			service.ViewMu.RLock()
			loaded := service.sessionLoaded(sessionID)
			service.ViewMu.RUnlock()
			return loaded, service.components.residencyRuntime.ContentUnloaded(sessionID)
		},
		Resume: service.components.sessionResume.Resume,
		RouteSigil: func(ctx context.Context, sessionID, input string) error {
			ctx = task_context.WithSessionID(ctx, sessionID)
			return service.components.submission.Submit(ctx, input)
		},
		// 闭包而不是方法值：装配顺序里 conversationTurn 尚未就位，方法值会在
		// 这里立刻解引用，闭包把它推迟到提交那一刻。
		Submit: func(ctx context.Context, sessionID, text string, images []dto.ComposerImage) error {
			return service.components.conversationTurn.submission.SubmitForWithImages(ctx, sessionID, text, images)
		},
		SubmitReceipt: func(
			ctx context.Context,
			sessionID, text string,
			images []dto.ComposerImage,
			clientMsgID string,
		) (dto.ChatReceipt, error) {
			return service.components.conversationTurn.submission.SubmitForWithImagesReceipt(
				ctx, sessionID, text, images, clientMsgID,
			)
		},
		// 带文档附件的提交与图片走同一个 conversation submission owner，只有
		// "多一类附件要携带"这一处差异；准入顺序不在装配层重写。
		DocumentModelInput: func(
			ctx context.Context,
			sessionID string,
			documents []dto.ComposerDocument,
		) (string, error) {
			resolver, ok := service.Deps.Runtime.(interface {
				DocumentModelInput(context.Context, string, []dto.ComposerDocument) (string, error)
			})
			if !ok {
				return "", errors.New("document model input resolver is not wired")
			}
			return resolver.DocumentModelInput(ctx, sessionID, documents)
		},
		SubmitWithAttachments: func(
			ctx context.Context,
			sessionID, text string,
			images []dto.ComposerImage,
			documents []dto.ComposerDocument,
			modelInput string,
		) error {
			_, err := service.components.conversationTurn.submission.SubmitForWithAttachmentsModelReceipt(
				ctx, sessionID, text, images, documents, modelInput, "",
			)
			return err
		},
		SubmitWithAttachmentsReceipt: func(
			ctx context.Context,
			sessionID, text string,
			images []dto.ComposerImage,
			documents []dto.ComposerDocument,
			modelInput, clientMsgID string,
		) (dto.ChatReceipt, error) {
			return service.components.conversationTurn.submission.SubmitForWithAttachmentsModelReceipt(
				ctx, sessionID, text, images, documents, modelInput, clientMsgID,
			)
		},
	})
}

func (service *Service) assembleTerminalHandlerApplication() {
	service.components.terminalHandler = task_context.NewTerminalHandler(task_context.TerminalHandlerDeps{
		EnsurePlanProjection: service.ensureViewPlanProjection,
		VerifyAndApply:       service.components.tasks.VerifyAndApply,
		MirrorTask:           service.mirrorActiveTaskAfterTerminal,
		MirrorPlan:           service.mirrorActivePlanAfterTerminal,
	})
}

func (service *Service) assembleFaultGuardApplication() {
	service.components.faultGuardApplication = applicationlifecycle.NewFaultGuard(applicationlifecycle.FaultGuardDeps{
		EnterDegraded: func() bool {
			service.ViewMu.Lock()
			defer service.ViewMu.Unlock()
			service.closed = true
			service.draining = true
			for _, sid := range service.sessions.UnitIDs() {
				if unit := service.sessions.Unit(sid); unit != nil {
					if cancel := unit.CancelFunc(); cancel != nil {
						cancel()
					}
				}
			}
			return true
		},
		StopCatalog: func() {
			service.components.sessions.StopCatalogRefresh()
		},
		CloseSessions: service.sessions.Close,
		StopConsumers: func() {
			if service.components.workTableRuntime != nil {
				service.components.workTableRuntime.StopLifecycleConsumers()
			}
		},
		CloseWorkTable: func() {
			if service.components.workTableRuntime != nil {
				service.components.workTableRuntime.Close()
			}
		},
		ShutdownApproval: service.Approval.Shutdown,
		PublishExit: func() {
			service.Events.Publish(EventExitRequested, 0, "", nil)
		},
	})
}

func (service *Service) assembleGoalApplication() {
	service.components.goalApplication = applicationgoal.New(applicationgoal.Deps{
		Coordinator: func() applicationgoal.CoordinatorPort {
			if service == nil {
				return nil
			}
			return service.components.goal
		},
		Refresh:        service.refreshGoalRuntimeProjection,
		WriteSessionID: task_context.SessionIDFromContext,
		ReadSessionID:  task_context.SessionIDFromContext,
		// 续跑两层状态随治理视图一起发布（横条只读这一份，见 §2.8.1）。
		Continuation: func(sessionID string) *dto.GoalContinuationView {
			if runtime := service.components.workTableRuntime; runtime != nil {
				return runtime.ContinuationView(sessionID)
			}
			return nil
		},
		// 合并策略的全局那一层（limits.continuation 的两格生效值；零值 = 关）。
		// 只递两格、不把 kernel/limit 整块类型带进装配根（limit 基础包只走 policy 门面）。
		ContinuationLimits: func() applicationgoal.ContinuationLimits {
			limits := applicationpolicy.Get().Continuation
			return applicationgoal.ContinuationLimits{
				Enabled:     limits.Enabled,
				MaxAttempts: limits.MaxAttemptsPerGoal,
			}
		},
		// ⏸/⟳ 的写入口：只走 pull 通道（写位 → 下一次轮边界读位）。
		PauseContinuation:    service.pauseGoalContinuation,
		ContinueContinuation: service.continueGoalContinuation,
		// 用户此刻看着的会话（桥面 ⏸/⟳ 的路由目标）。
		CurrentSessionID: service.currentViewSessionID,
	})
}

func (service *Service) assemblePolicySwitchApplication(skillActivation applicationpolicy.SkillActivationPort) {
	activateSkill := func(name string, plugins []string) (model.SkillInfo, error) {
		if service == nil {
			return model.SkillInfo{}, errors.New("service is not initialized")
		}
		if len(plugins) == 0 {
			return skillActivation.Activate(name, service.Deps.Skills, service.applySkill)
		}
		return skillActivation.ActivateScoped(name, service.Deps.Skills, plugins, service.applySkill)
	}
	service.components.policyApplication = applicationpolicy.NewSwitch(applicationpolicy.SwitchDeps{
		ActivateSkill: func(name string) (model.SkillInfo, error) {
			return activateSkill(name, nil)
		},
		ActivateSkillScoped: activateSkill,
		SetReasoningEffort:  service.knobs.SetReasoningEffort,
		SetLoopLimit:        service.knobs.SetLoopLimit,
		SetReleaseWindow: func(window int) (int, error) {
			return switching.SetReleaseWindow(service.releaseWindowDeps(), window)
		},
		ReleaseWindow: func() int {
			return switching.ReleaseWindow(service.releaseWindowDeps())
		},
		CurrentViewSessionID: service.currentViewSessionID,
		PersistProfile:       service.persistPermissionProfile,
		PersistAllowDesktop:  service.persistPermissionAllowDesktop,
		PersistAllowNet:      service.persistPermissionAllowNet,
		SetUnitProfile: func(sessionID, profile string) {
			service.ViewMu.Lock()
			defer service.ViewMu.Unlock()
			service.sessionUnitLocked(sessionID).SetPermissionProfile(profile)
		},
		SetUnitAllowDesktop: func(sessionID string, allow bool) {
			service.ViewMu.Lock()
			defer service.ViewMu.Unlock()
			service.sessionUnitLocked(sessionID).SetPermissionAllowDesktop(allow)
		},
		SetUnitAllowNet: func(sessionID string, allow bool) {
			service.ViewMu.Lock()
			defer service.ViewMu.Unlock()
			service.sessionUnitLocked(sessionID).SetPermissionAllowNet(allow)
		},
		SetApprovalAuto: func(sessionID string, full bool) {
			if service.Approval != nil {
				service.Approval.SetPermissionAutoApprovalFor(sessionID, full)
			}
		},
		SetRuntimeProfile: func(sessionID, profile string) error {
			if service.Deps.Runtime == nil {
				return nil
			}
			return service.Deps.Runtime.SetPermissionProfileFor(sessionID, profile)
		},
		SetRuntimeDesktop: func(sessionID string, allow bool) error {
			if service.Deps.Runtime == nil {
				return nil
			}
			service.Deps.Runtime.SetAllowDesktopFor(sessionID, allow)
			return nil
		},
		SetRuntimeAllowNet: func(sessionID string, allow bool) error {
			if service.Deps.Runtime == nil {
				return nil
			}
			service.Deps.Runtime.SetAllowNetFor(sessionID, allow)
			return nil
		},
		EffectiveProfile:      service.permissionProfileForSession,
		EffectiveAllowDesktop: service.permissionAllowDesktopForSession,
		EffectiveAllowNet:     service.permissionAllowNetForSession,
		ResolveApprovals: func(sessionID string) {
			if service.Approval != nil {
				service.Approval.ResolveAllFor(sessionID, contract.ApprovalDecision{OptionID: "allow"})
			}
		},
		PublishProfile: func(sessionID, effective string, allowDesktop, allowNet bool) {
			service.ViewMu.Lock()
			service.Core.Snapshot.Runtime.PermissionProfile = effective
			service.Core.Snapshot.Runtime.AllowDesktop = allowDesktop
			service.Core.Snapshot.Runtime.AllowNet = allowNet
			service.Core.Snapshot.Runtime.FullAccess = dto.PermissionProfileIsFullAccess(effective)
			revision := service.components.view.BumpLocked()
			runtime := model.CloneRuntimeState(service.Core.Snapshot.Runtime)
			service.ViewMu.Unlock()
			service.publishSessionEvent(EventRuntimeChanged, revision, "", sessionID, runtime)
		},
		LegacyProfile:  service.permissionLegacyProfile,
		EnsureViewIdle: service.knobs.EnsureViewIdle,
		CycleEffort: func() (string, error) {
			return service.effortManager.Cycle()
		},
		ApplyEffort: func(level string) error {
			return service.effortManager.Apply(level)
		},
		SyncReasoningEffort: service.syncSessionReasoningEffort,
		CurrentEffort: func() string {
			return service.effortManager.Current()
		},
		RenderPrompt: func() string { return service.promptStack.Render() },
		SetSystemPrompt: func(sessionID, prompt string) {
			if !contract.SetSystemPromptFor(service.Deps.Engine, sessionID, prompt) {
				service.Deps.Engine.SetSystemPrompt(prompt)
			}
		},
		CommitEffort: func(sessionID, effort, _ string, _ int) {
			service.ViewMu.Lock()
			if unit := service.sessions.Unit(sessionID); unit != nil {
				unit.SetEffortLevel(effort)
			}
			service.Core.Snapshot.Runtime.Effort = effort
			service.knobs.SeedReadings(prompt.ReasoningEffortFor(effort), prompt.MaxLoops(effort))
			reasoning := service.knobs.ReasoningEfforts()
			loop := service.knobs.LoopLimit()
			service.Core.Snapshot.Runtime.ReasoningEffort = reasoning
			service.Core.Snapshot.Runtime.LoopLimit = loop
			revision := service.components.view.BumpLocked()
			runtime := model.CloneRuntimeState(service.Core.Snapshot.Runtime)
			service.ViewMu.Unlock()
			service.publishSessionEvent(EventRuntimeChanged, revision, "", service.currentViewSessionID(), runtime)
		},
		AnyChatRunning: func() bool {
			service.ViewMu.RLock()
			running := service.anyChatRunningLocked()
			service.ViewMu.RUnlock()
			return running
		},
		ActivatePlugin:   service.Deps.Plugins.Activate,
		DeactivatePlugin: service.Deps.Plugins.Deactivate,
		ReloadPlugins: func(ctx context.Context) error {
			if service.Deps.PluginReload == nil {
				return errors.New("插件重扫未装配：宿主没有提供插件目录重扫能力")
			}
			return service.Deps.PluginReload.ReloadPlugins(ctx)
		},
		ReadPluginDocument: func(ctx context.Context, pluginName, kind, skillName string) (dto.PluginDocument, error) {
			if service.Deps.PluginDocs == nil {
				return dto.PluginDocument{}, errors.New("插件文档读取未装配：宿主没有提供插件文档只读能力")
			}
			return service.Deps.PluginDocs.ReadPluginDocument(ctx, pluginName, kind, skillName)
		},
		ClearHistory:  service.Deps.Engine.ClearHistory,
		ResetPrompt:   service.promptStack.Reset,
		CurrentPlugin: service.Deps.Plugins.Current,
		ReapplyEffort: service.reapplyEffortAfterPluginSwitch,
		SetPluginSystemPrompt: func(prompt string) {
			service.Deps.Engine.SetSystemPrompt(prompt)
		},
		BuildSystemPrompt: func() { service.components.prompts.BuildSystemPrompt() },
		ReapplySessionPrompt: func(sessionID string) string {
			return service.components.prompts.ReapplySessionSystemPrompt(sessionID)
		},
		ResetConversation: func(message string) {
			service.components.view.ResetConversation(message)
		},
		CollectProjection: func(ctx context.Context) view_state.RuntimeStateProjection {
			return service.components.view.CollectRuntimeProjection(ctx)
		},
		CommitProjection: func(_ context.Context, projection view_state.RuntimeStateProjection) {
			service.ViewMu.Lock()
			service.components.view.ApplyRuntimeProjectionLocked(projection)
			revision := service.components.view.BumpLocked()
			runtime := model.CloneRuntimeState(service.Core.Snapshot.Runtime)
			service.ViewMu.Unlock()
			service.publishSessionEvent(EventRuntimeChanged, revision, "", service.currentViewSessionID(), runtime)
			service.publishRuntimeProjections()
		},
	})
}

func (service *Service) assembleFrontendSnapshotApplication() {
	service.components.frontendSnapshot = view_state.NewSnapshotApplication(service.components.view, view_state.SnapshotDeps{
		Status: func(sessionID string) model.SessionStatus {
			return service.components.view.SessionStatusLocked(sessionID)
		},
		DraftRow: func() *model.SessionInfo {
			if service.draft == nil || service.draft.ID == "" {
				return nil
			}
			slot := *service.draft
			return &model.SessionInfo{
				ID:        slot.ID,
				Name:      draftSessionName,
				UpdatedAt: slot.UpdatedAt,
				Status:    SessionStatusDraft,
			}
		},
		Annotate:            service.components.editFork.annotation.Annotate,
		LatestTranscriptSeq: service.components.tasks.LatestTranscriptSeqFor,
		ProjectDraftWorkspace: func(snapshot *model.Snapshot) {
			service.components.view.ProjectDraftWorkspaceLocked(snapshot)
		},
		WithLiveRows: func(rows []model.SessionInfo) []model.SessionInfo {
			return service.components.view.WithLiveSessionRowsLocked(rows)
		},
		EnrichRows: func(rows []model.SessionInfo) []model.SessionInfo {
			return service.enrichSessionStatusFacts(service.components.view.EnrichDirectoryRowsLocked(rows))
		},
		Boards: func(sessionID string) []model.BoardSnapshot {
			if service.components.workTableRuntime == nil {
				return nil
			}
			return service.components.workTableRuntime.BoardsSnapshot(sessionID)
		},
	})
	service.components.frontendSnapshot.BindToolResultBudget(view_state.NewToolResultBudget(view_state.ToolResultBudgetDeps{
		Limit: snapshotToolOutputLimit,
		Preview: func(content string, limit int) (string, bool) {
			return service.components.residency.Preview(content, limit)
		},
		Archive: func(name, content string) string {
			return service.components.tasks.StoreToolResultLocked(name, content).Ref
		},
	}))
}
