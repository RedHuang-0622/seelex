package gui

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	frameworksession "github.com/RedHuang-0622/Seele/session"
	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/application/assembly"
	"github.com/RedHuang-0622/seelex/application/event"
	applicationexecution "github.com/RedHuang-0622/seelex/application/execution"
	applicationreview "github.com/RedHuang-0622/seelex/application/review"
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	seelexctxsearch "github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/search"
	inputrouter "github.com/RedHuang-0622/seelex/backend/engine/input"
	limitapproval "github.com/RedHuang-0622/seelex/backend/limit/approval"
	"github.com/RedHuang-0622/seelex/backend/multiagent/teamwork"
	reviewtool "github.com/RedHuang-0622/seelex/backend/tool/review"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/host"
	"github.com/RedHuang-0622/seelex/internal/testutil"
	middlehistory "github.com/RedHuang-0622/seelex/middle/switch/history"
)

type guiChainEngine struct {
	*testutil.EmbeddedChatEngine
	hooks     *frameworksession.LoopHooks
	mu        sync.Mutex
	history   []application.EngineMessage
	sessionID string
}

func (engine *guiChainEngine) ChatStream(ctx context.Context, input string, onChunk func(string)) (string, error) {
	engine.mu.Lock()
	engine.history = append(engine.history, application.EngineMessage{Role: "user", Content: input, ContentSet: true})
	engine.mu.Unlock()
	if onChunk != nil {
		onChunk("preparing")
	}
	info := frameworksession.ToolCallInfo{Turn: 0, Name: "todolist_init", Arguments: `{"items":["inspect"]}`}
	engine.hooks.OnToolStart(ctx, info)
	info.Result = `{"done":0,"items":[{"done":false,"text":"inspect"}],"total":1}`
	info.Duration = time.Millisecond
	engine.hooks.OnToolComplete(ctx, info)
	engine.mu.Lock()
	engine.history = append(engine.history,
		application.EngineMessage{Role: "assistant", ToolCalls: []application.EngineToolCall{{ID: "call-todo-1", Name: info.Name, Arguments: info.Arguments}}},
		application.EngineMessage{Role: "tool", ToolCallID: "call-todo-1", Name: info.Name, Content: info.Result, ContentSet: true},
		application.EngineMessage{Role: "assistant", Content: "done", ContentSet: true},
	)
	engine.mu.Unlock()
	return "done", nil
}

func (engine *guiChainEngine) History() []application.EngineMessage {
	engine.mu.Lock()
	defer engine.mu.Unlock()
	return append([]application.EngineMessage(nil), engine.history...)
}
func (engine *guiChainEngine) ClearHistory() {
	engine.mu.Lock()
	engine.history = nil
	engine.mu.Unlock()
}
func (*guiChainEngine) ReplaceHistory(string, []application.EngineMessage) error { return nil }
func (engine *guiChainEngine) SessionID() string                                 { return engine.sessionID }
func (engine *guiChainEngine) StartSession() string {
	engine.sessionID = "gui-chain-session"
	return engine.sessionID
}
func (engine *guiChainEngine) ActivateSession(sessionID string) error {
	engine.mu.Lock()
	defer engine.mu.Unlock()
	engine.sessionID = sessionID
	engine.history = nil
	return nil
}
func (*guiChainEngine) SetSystemPrompt(string)               {}
func (*guiChainEngine) SetMaxLoops(int)                      {}
func (*guiChainEngine) TraceText() string                    { return "" }
func (*guiChainEngine) TokenCount() string                   { return "0" }
func (*guiChainEngine) AppendHistory(contract.EngineMessage) {}
func (*guiChainEngine) SubAgentTree() []dto.SubAgentTreeNode { return nil }

type guiChainRuntime struct {
	mu                  sync.Mutex
	fullAccess          bool
	fullAccessBySession map[string]bool
	sessionAllowDesktop map[string]bool
}

func (*guiChainRuntime) Model() string                       { return "test-model" }
func (*guiChainRuntime) Provider() string                    { return "test-provider" }
func (*guiChainRuntime) Accounts() []application.AccountInfo { return nil }
func (*guiChainRuntime) SelectAccount(string) bool           { return true }
func (*guiChainRuntime) VisibleTools(context.Context) []application.Tool {
	return []application.Tool{{Name: "todolist_init"}}
}
func (*guiChainRuntime) ActivePlugin() string { return "default" }
func (runtime *guiChainRuntime) FullAccess() bool {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	return runtime.fullAccess
}
func (runtime *guiChainRuntime) SetFullAccess(on bool) {
	runtime.SetFullAccessFor("", on)
}
func (runtime *guiChainRuntime) SetFullAccessFor(sessionID string, on bool) {
	runtime.mu.Lock()
	if sessionID == "" {
		runtime.fullAccess = on
	} else {
		if runtime.fullAccessBySession == nil {
			runtime.fullAccessBySession = map[string]bool{}
		}
		runtime.fullAccessBySession[sessionID] = on
	}
	runtime.mu.Unlock()
}
func (*guiChainRuntime) SetRuntimeVisibilityProjection(assemble.RuntimeVisibilityProjection) {}
func (*guiChainRuntime) SetParentEvidenceProjection(assemble.ParentEvidenceProjection)       {}
func (runtime *guiChainRuntime) PermissionProfile() string {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	if runtime.fullAccess {
		return string(dto.PermissionProfileFull)
	}
	return string(dto.PermissionProfileConfirm)
}
func (runtime *guiChainRuntime) SetAllowDesktopFor(sessionID string, allow bool) {
	runtime.mu.Lock()
	if runtime.sessionAllowDesktop == nil {
		runtime.sessionAllowDesktop = map[string]bool{}
	}
	runtime.sessionAllowDesktop[sessionID] = allow
	runtime.mu.Unlock()
}

func (runtime *guiChainRuntime) SetPermissionProfileFor(sessionID, profile string) error {
	normalized, err := dto.NormalizePermissionProfile(profile)
	if err != nil {
		return err
	}
	runtime.SetFullAccessFor(sessionID, normalized == string(dto.PermissionProfileFull))
	return nil
}
func (*guiChainRuntime) DrainSubagentContexts() []string                 { return nil }
func (*guiChainRuntime) SetSubagentPolicy(dto.SubagentPolicy)            {}
func (*guiChainRuntime) SetSubagentPolicyFor(string, dto.SubagentPolicy) {}
func (*guiChainRuntime) BindProjectRoot(string) error                    { return nil }
func (*guiChainRuntime) UnbindProjectRoot()                              {}
func (*guiChainRuntime) BindProjectRootFor(string, string) error         { return nil }
func (*guiChainRuntime) UnbindProjectRootFor(string)                     {}
func (*guiChainRuntime) SetCurrentTaskBatch(string, string)              {}
func (*guiChainRuntime) TodoSnapshot() []dto.TodoItem                    { return nil }
func (*guiChainRuntime) SetTodoStatus(int, dto.TodoItemStatus) error     { return nil }
func (*guiChainRuntime) TaskSnapshot() []dto.TaskRecord                  { return nil }
func (*guiChainRuntime) TaskSnapshotFor(string) []dto.TaskRecord         { return nil }
func (*guiChainRuntime) ReleaseSessionAsync(string) int                  { return 0 }
func (*guiChainRuntime) AsyncPendingFor(string) int                      { return 0 }
func (*guiChainRuntime) AsyncRunsSnapshot() []dto.AsyncRunRecord         { return nil }
func (*guiChainRuntime) AsyncOutputTail(string, int) dto.AsyncOutputTail {
	return dto.AsyncOutputTail{}
}
func (*guiChainRuntime) AsyncRunEvents() <-chan struct{} { return nil }
func (*guiChainRuntime) TaskAdd(dto.TaskSpec) (dto.TaskRecord, bool, error) {
	return dto.TaskRecord{}, false, nil
}
func (*guiChainRuntime) TaskAddFor(string, dto.TaskSpec) (dto.TaskRecord, bool, error) {
	return dto.TaskRecord{}, false, nil
}
func (*guiChainRuntime) ResolveTaskByKey(string) (dto.TaskRecord, bool, error) {
	return dto.TaskRecord{}, false, nil
}
func (*guiChainRuntime) ResolveTaskByKeyFor(string, string) (dto.TaskRecord, bool, error) {
	return dto.TaskRecord{}, false, nil
}
func (*guiChainRuntime) TaskSetStatus(string, dto.TaskStatus, string) (dto.TaskRecord, error) {
	return dto.TaskRecord{}, nil
}
func (*guiChainRuntime) TaskSetStatusFor(string, string, dto.TaskStatus, string) (dto.TaskRecord, error) {
	return dto.TaskRecord{}, nil
}
func (*guiChainRuntime) TaskAttachParticipant(string, string) (dto.TaskRecord, error) {
	return dto.TaskRecord{}, nil
}
func (*guiChainRuntime) TaskChangedChannel() <-chan dto.TaskRecord { return nil }
func (*guiChainRuntime) SubagentTreeEvents() <-chan struct{}       { return nil }
func (*guiChainRuntime) TakeServedRoute(string) (dto.ServedRoute, bool) {
	return dto.ServedRoute{}, false
}
func (*guiChainRuntime) SwitchSessionTasks(string, []dto.TaskRecord) {}
func (*guiChainRuntime) SetSessionWorkspace(string, string)          {}
func (*guiChainRuntime) ScheduledCommands() []assemble.ScheduledCommandInfo {
	return nil
}
func (*guiChainRuntime) ScheduledTasksSnapshot() []assemble.ScheduledTaskStatus {
	return nil
}
func (*guiChainRuntime) ScheduleTask(context.Context, assemble.ScheduledTaskSpec) (*assemble.ScheduledTaskStatus, error) {
	return nil, nil
}
func (*guiChainRuntime) UpdateScheduledTask(context.Context, string, assemble.ScheduledTaskSpec) (*assemble.ScheduledTaskStatus, error) {
	return nil, nil
}
func (*guiChainRuntime) CancelScheduledTask(string) error    { return nil }
func (*guiChainRuntime) ClearSubagentTree() error            { return nil }
func (*guiChainRuntime) RestoreSubagentAnchors(string) error { return nil }

func (*guiChainRuntime) ListSubagentRecovery(string) ([]dto.SubagentRecoveryView, error) {
	return nil, nil
}

func (*guiChainRuntime) ResumeInterruptedSubagents(context.Context, string) (dto.SubagentResumeReport, error) {
	return dto.SubagentResumeReport{}, nil
}

func (*guiChainRuntime) ResumeSubagent(context.Context, string, string) (dto.SubagentResumeResult, error) {
	return dto.SubagentResumeResult{}, nil
}

func (*guiChainRuntime) ForkSubagents(context.Context, string, []dto.SubagentForkSpec) (string, error) {
	return "", nil
}

func (*guiChainRuntime) SetSubagentParentRepairer(func(string) error) {}

func (*guiChainRuntime) SearchHistory(context.Context, string, int) (seelexctxsearch.Result, error) {
	return seelexctxsearch.Result{}, nil
}

type guiChainPlugins struct{}

func (*guiChainPlugins) All() []application.PluginInfo          { return nil }
func (*guiChainPlugins) Activate(context.Context, string) error { return nil }
func (*guiChainPlugins) Deactivate(context.Context) error       { return nil }
func (*guiChainPlugins) Current() (application.PluginInfo, bool) {
	return application.PluginInfo{Name: "default"}, true
}

type guiChainSkills struct{}

func (*guiChainSkills) All() []application.SkillInfo { return nil }
func (*guiChainSkills) Get(string) (application.SkillInfo, bool) {
	return application.SkillInfo{}, false
}

type guiChainSessions struct{}

func (*guiChainSessions) SaveCurrent(string) error                                { return nil }
func (*guiChainSessions) Delete(string) error                                     { return nil }
func (*guiChainSessions) List() []application.SessionInfo                         { return nil }
func (*guiChainSessions) LoadHistory(string) ([]application.EngineMessage, error) { return nil, nil }
func (*guiChainSessions) LoadHistoryRange(string, int, int) ([]application.EngineMessage, int, error) {
	return nil, 0, nil
}
func (*guiChainSessions) SetWorkspace(string) {}
func (*guiChainSessions) Workspace() string   { return "" }

// guiChainExternalPorts 是 gui 测试包自己的端口表：生产装配表在 boot，而 boot
// 反过来 import gui，包内测试不能引用它，因此这里按 owner 直接构造同一组实现。
func guiChainExternalPorts(runtime contract.RuntimePort) assembly.ExternalPorts {
	return assembly.ExternalPorts{
		HistoryWindow:      middlehistory.Assembler{},
		Residency:          host.NewResidencyPort(),
		ConversationStream: host.NewConversationStreamPort(),
		AccountWindow:      host.NewAccountWindowPolicy(),
		SkillActivation:    host.NewSkillActivationPort(),
		SessionRecords:     host.NewSessionRecordsPort(),
		ErrorPresentation:  host.NewErrorPresentationPort(),
		ApprovalFactory: func(events event.Hub) contract.ApprovalBroker {
			return limitapproval.NewApprovalBroker(events)
		},
		CommandRegistry: func() contract.CommandRegistryPort {
			return inputrouter.NewCommandRegistry()
		},
		InputRouter: func(handlers contract.InputRouteHandlers) contract.InputDispatcher {
			return inputrouter.NewRouter(inputrouter.RouteHandlers{
				Command:      handlers.Command,
				Plugin:       handlers.Plugin,
				Skill:        handlers.Skill,
				Conversation: handlers.Conversation,
			})
		},
		RoleSessions: host.NewRoleSessionsFactory(),
		TeamworkBoardReader: func(runtime contract.RuntimePort) applicationexecution.BoardReader {
			return teamwork.NewBoardReader(runtime)
		},
		HostSessionForToolCall: assemble.HostSessionForToolCall,
		Goal:                   host.NewGoalCoordinator(runtime),
		ReviewProcessor: func(owner applicationreview.Host) applicationreview.RequestProcessor {
			return reviewtool.NewRequests(owner)
		},
	}
}

// newGUIChainApplication 返回一条真实流水线、按同一份 owner 绑好的 GUI 依赖表
// 与审批端口。
func newGUIChainApplication(t *testing.T) (*assembly.Service, Dependencies, application.ApprovalBroker) {
	t.Helper()
	events := event.NewEventHub()
	approval := limitapproval.NewApprovalBroker(events)
	hooks := assembly.NewToolHookBridge()
	engine := &guiChainEngine{hooks: hooks.Hooks()}
	runtime := &guiChainRuntime{}
	app, err := assembly.New(application.Dependencies{
		Engine: engine, Runtime: runtime, Plugins: &guiChainPlugins{},
		Skills: &guiChainSkills{}, Sessions: &guiChainSessions{}, Events: events, Approval: approval,
	}, guiChainExternalPorts(runtime))
	if err != nil {
		t.Fatal(err)
	}
	hooks.Bind(app)
	components := assembly.ComponentsFor(app)
	t.Cleanup(components.Runtime.Lifecycle.Shutdown)
	return app, frontendDependencies(app), approval
}

func TestGUIBackendPortRelaysToolCompletion(t *testing.T) {
	service, deps, _ := newGUIChainApplication(t)
	bridge, err := NewBridge(deps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	emitted := make(chan emittedEvent, 16)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		bridge.Stop()
	})
	bridge.Start(ctx, func(_ context.Context, name string, payload any) {
		emitted <- emittedEvent{name: name, payload: payload}
	})
	if ready := waitEmitted(t, emitted); ready.name != "seelex:ready" {
		t.Fatalf("first GUI event = %q, want seelex:ready", ready.name)
	}
	if err := bridge.Submit("inspect the project"); err != nil {
		t.Fatal(err)
	}

	var completed application.Message
	deadline := time.After(2 * time.Second)
	for completed.Tool == nil {
		select {
		case item := <-emitted:
			if item.name != eventName {
				continue
			}
			event, ok := item.payload.(application.Event)
			if !ok || event.Kind != application.EventToolCompleted {
				continue
			}
			if err := json.Unmarshal(event.Payload, &completed); err != nil {
				t.Fatal(err)
			}
		case <-deadline:
			t.Fatal("GUI backend port did not relay tool.completed")
		}
	}
	if completed.Tool.Name != "todolist_init" || completed.Tool.Status != dto.ToolEventSuccess {
		t.Fatalf("GUI tool completion = %#v", completed.Tool)
	}
	idleContext, idleCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer idleCancel()
	if err := assembly.ComponentsFor(service).Runtime.Lifecycle.WaitForIdle(idleContext); err != nil {
		t.Fatal(err)
	}
	found := false
	toolChainSnapshot, toolChainErr := bridge.Snapshot()
	if toolChainErr != nil {
		t.Fatal(toolChainErr)
	}
	for _, message := range toolChainSnapshot.Conversation {
		if message.Tool != nil && message.Tool.Name == "todolist_init" && message.Tool.Status == dto.ToolEventSuccess {
			found = true
		}
	}
	if !found {
		t.Fatal("Bridge.Snapshot did not retain completed tool state")
	}
}

func TestGUIBackendFullAccessReleasesPendingApproval(t *testing.T) {
	service, deps, approval := newGUIChainApplication(t)
	bridge, err := NewBridge(deps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	emitted := make(chan emittedEvent, 16)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	bridge.Start(ctx, func(_ context.Context, name string, payload any) {
		emitted <- emittedEvent{name: name, payload: payload}
	})
	t.Cleanup(bridge.Stop)
	if ready := waitEmitted(t, emitted); ready.name != "seelex:ready" {
		t.Fatalf("first GUI event = %q, want seelex:ready", ready.name)
	}
	decision := make(chan application.ApprovalDecision, 1)
	viewSnapshot, viewSnapshotErr := assembly.ComponentsFor(service).Session.Snapshot.Snapshot()
	if viewSnapshotErr != nil {
		t.Fatal(viewSnapshotErr)
	}
	viewSessionID := viewSnapshot.Session.ID
	go func() {
		value, requestErr := approval.Request(context.Background(), application.ApprovalRequest{
			ID: "approval-gui", SessionID: viewSessionID, Question: "run tool?",
			Options: []application.InteractionOption{{ID: "allow", Label: "Allow"}},
		})
		if requestErr == nil {
			decision <- value
		}
	}()
	deadline := time.Now().Add(time.Second)
	approvalSnapshot, approvalSnapshotErr := bridge.Snapshot()
	if approvalSnapshotErr != nil {
		t.Fatal(approvalSnapshotErr)
	}
	for approvalSnapshot.Interaction == nil && time.Now().Before(deadline) {
		approvalSnapshot, approvalSnapshotErr = bridge.Snapshot()
		if approvalSnapshotErr != nil {
			t.Fatal(approvalSnapshotErr)
		}
		time.Sleep(time.Millisecond)
	}
	if approvalSnapshot.Interaction == nil {
		t.Fatal("pending approval did not reach Bridge.Snapshot")
	}
	if _, err := bridge.SetFullAccess(true); err != nil {
		t.Fatal(err)
	}
	select {
	case value := <-decision:
		// 全权结案只放行本笔（"allow"）：自动放行不得在共享 checker 里留
		// 永久 allow 规则（见 approval.ApprovalBroker.ResolveAllFor）。
		if value.OptionID != "allow" {
			t.Fatalf("full access decision = %q, want allow", value.OptionID)
		}
	case <-time.After(time.Second):
		t.Fatal("Bridge.SetFullAccess did not release pending approval")
	}
	autoDecision, autoErr := approval.Request(context.Background(), application.ApprovalRequest{
		ID: "approval-after-full-access", SessionID: viewSessionID, PermissionRequest: true,
	})
	if autoErr != nil || autoDecision.OptionID != "allow" {
		t.Fatalf("post-toggle permission decision = %#v, err=%v", autoDecision, autoErr)
	}
	// 其它会话的权限请求不受本次全权影响（会话级归属）：它必须进入待批等
	// 用户表态，而不是被静默放行。
	go func() {
		_, _ = approval.Request(context.Background(), application.ApprovalRequest{
			ID: "approval-other-session", SessionID: "session-other", PermissionRequest: true,
		})
	}()
	otherDeadline := time.Now().Add(time.Second)
	for len(approval.PendingBySession("session-other")) == 0 && time.Now().Before(otherDeadline) {
		time.Sleep(time.Millisecond)
	}
	if pending := approval.PendingBySession("session-other"); len(pending) != 1 {
		t.Fatal("其它会话的权限请求被视图会话的全权静默放行（跨会话污染）")
	}
	if err := approval.Resolve("approval-other-session", application.ApprovalDecision{OptionID: "deny"}); err != nil {
		t.Fatal(err)
	}
	foundRuntimeChanged := false
	eventDeadline := time.After(time.Second)
	for !foundRuntimeChanged {
		select {
		case item := <-emitted:
			if item.name != eventName {
				continue
			}
			event, ok := item.payload.(application.Event)
			if !ok || event.Kind != application.EventRuntimeChanged {
				continue
			}
			var runtime application.RuntimeState
			if err := json.Unmarshal(event.Payload, &runtime); err != nil {
				t.Fatal(err)
			}
			foundRuntimeChanged = runtime.FullAccess
		case <-eventDeadline:
			t.Fatal("Bridge.SetFullAccess did not relay runtime.changed to seelex:event")
		}
	}
	bridgeSnapshot, bridgeSnapshotErr := bridge.Snapshot()
	if bridgeSnapshotErr != nil {
		t.Fatal(bridgeSnapshotErr)
	}
	snapshot := bridgeSnapshot
	if !snapshot.Runtime.FullAccess || snapshot.Interaction != nil {
		t.Fatalf("GUI full access snapshot = full_access:%v interaction:%#v", snapshot.Runtime.FullAccess, snapshot.Interaction)
	}
}
