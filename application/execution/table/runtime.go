package table

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync"

	"github.com/RedHuang-0622/seelex/application/event"
	"github.com/RedHuang-0622/seelex/application/execution/board/boardset"
	taskcontext "github.com/RedHuang-0622/seelex/application/execution/taskcontext"
	viewstate "github.com/RedHuang-0622/seelex/application/session/viewstate"
	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/sessionpolicy"
	kernelstate "github.com/RedHuang-0622/seelex/kernel/state"
	worktable "github.com/RedHuang-0622/seelex/kernel/worktable"
)

// RuntimeDeps supplies the host facts needed by the WorkTable runtime. The
// runtime owns synchronization of Plan/subagent sources, lifecycle consumers
// and WorkTable publication; it does not own Agent execution or persistence.
type RuntimeDeps struct {
	Core                             *kernelstate.Core
	Tasks                            *taskcontext.Coordinator
	View                             *viewstate.Coordinator
	Limits                           func() worktable.Limits
	CloseTerminalSubagentToolRecords func([]dto.SubAgentTreeNode)
	SubAgentTree                     func() []dto.SubAgentTreeNode
	PublishBoardChanged              func(uint64, protocol.BoardChanged)
	PublishSessionEvent              func(event.EventKind, uint64, string, string, any) event.Event
	PersistTaskState                 func(context.Context, string, []dto.TaskRecord, uint64) error
	HandleLifecycleFault             func(any)
	TriggerAsync                     func(map[string]struct{}) int
	TriggerTeamwork                  func(map[string]struct{}) int
	AsyncTriggerEnabled              func() bool
	RuntimeSnapshot                  func() protocol.RuntimeState
	// Continuation 是自动续跑 gate（application/execution.ContinuationApplication）。
	// 缺省 = 这条通道不存在：不建信号源、不扫门，行为与接线前一致。
	Continuation ContinuationGate
}

// Runtime owns the in-memory WorkTable projection state and lifecycle
// consumers. It is intentionally independent from application/assembly.
type Runtime struct {
	deps          RuntimeDeps
	boards        *boardset.Registry
	persistMu     sync.Mutex
	persisted     map[string]uint64
	lifecycleStop chan struct{}
	lifecycleOnce sync.Once
	// continuationEvents 是回合休止点 → 续跑门的唤醒信号（缓冲区只为吸收突发：
	// 丢掉一条唤醒不会丢判据，见 continuation.go）。
	continuationEvents chan string
}

// NewRuntime constructs the WorkTable runtime.
func NewRuntime(deps RuntimeDeps) *Runtime {
	var continuationEvents chan string
	if deps.Continuation != nil {
		continuationEvents = make(chan string, 64)
	}
	return &Runtime{
		continuationEvents: continuationEvents,
		deps:               deps,
		boards:             boardset.NewRegistry(deps.Limits),
		persisted:          make(map[string]uint64),
	}
}

// NotePersistedFact advances one session's durable board watermark. The value
// comes from the existing draft/message writer; board code never invents it.
func (runtime *Runtime) NotePersistedFact(sessionID string, fact dto.PersistedFact) error {
	if runtime == nil || strings.TrimSpace(sessionID) == "" || fact.PersistedSeq == 0 {
		return nil
	}
	runtime.persistMu.Lock()
	if fact.PersistedSeq > runtime.persisted[sessionID] {
		runtime.persisted[sessionID] = fact.PersistedSeq
	}
	runtime.persistMu.Unlock()
	return runtime.persistTaskState(sessionID)
}

func (runtime *Runtime) persistedSeq(sessionID string) uint64 {
	if runtime == nil {
		return 0
	}
	runtime.persistMu.Lock()
	defer runtime.persistMu.Unlock()
	return runtime.persisted[sessionID]
}

// Close stops every domain board actor.
func (runtime *Runtime) Close() {
	if runtime == nil {
		return
	}
	if runtime.boards != nil {
		runtime.boards.Close()
	}
}

// RefreshLocked rebuilds the WorkTable projection while the caller holds the
// shared view write lock. Both inputs must have been sampled outside that lock.
func (runtime *Runtime) RefreshLocked(tasks []dto.TaskRecord, asyncRuns []dto.AsyncRunRecord) {
	// WorkTable is a frontend composition over domain boards now.
	_, _ = tasks, asyncRuns
}

// PublishTaskChanged publishes one task.changed increment.
func (runtime *Runtime) PublishTaskChanged(record dto.TaskRecord, revision uint64, requestID, sessionID string) {
	if runtime == nil || runtime.deps.Core == nil || runtime.deps.Core.Events == nil {
		return
	}
	if record.SessionID == "" {
		record.SessionID = sessionID
	}
	item := runtime.WorkItemForRecord(record, sessionID)
	runtime.publishSessionEvent(event.EventTaskChanged, revision, requestID, sessionID, protocol.TaskChangedEvent{TaskID: item.ID, Task: item})
	if err := runtime.persistTaskState(sessionID); err != nil {
		// 台账落盘失败是用户操作面的持久化问题（未绑定项目、磁盘占用、锁），
		// 不是破坏会话状态机的致命故障：内存台账仍然有效，本回合必须继续。
		// 交给 fault-guard repanic 会让一次 task_add 直接杀死整个会话
		// （2026-11-14 未绑定会话现场：工具无回执、后续请求全部 400）。
		log.Printf("[task-state] 会话 %s 任务台账落盘失败（内存台账继续可用）: %v", sessionID, err)
	}
}

// persistTaskState snapshots the session's whole TaskRecord aggregate at the
// current durable watermark. Revision allocation belongs to the injected
// persistence adapter; this runtime only supplies domain facts.
func (runtime *Runtime) persistTaskState(sessionID string) error {
	if runtime == nil || runtime.deps.PersistTaskState == nil ||
		strings.TrimSpace(sessionID) == "" || runtime.deps.Core == nil ||
		runtime.deps.Core.Deps.Runtime == nil {
		return nil
	}
	records := runtime.deps.Core.Deps.Runtime.TaskSnapshotFor(sessionID)
	return runtime.deps.PersistTaskState(
		context.Background(), sessionID,
		append([]dto.TaskRecord(nil), records...),
		runtime.persistedSeq(sessionID),
	)
}

// PublishTaskDeltas samples runtime facts outside the lock, rebuilds the
// WorkTable under the lock and publishes the immutable result afterwards.
func (runtime *Runtime) PublishTaskDeltas() {
	if runtime == nil || runtime.deps.Core == nil || runtime.deps.Core.Deps.Runtime == nil {
		return
	}
	tasks := runtime.deps.Core.Deps.Runtime.TaskSnapshot()
	asyncRuns := runtime.AsyncRuns()
	runtime.deps.Core.ViewMu.Lock()
	plan := worktable.ClonePlanForSync(runtime.deps.Core.Snapshot.Runtime.Plan)
	runtime.RefreshLocked(tasks, asyncRuns)
	runtime.deps.View.BumpLocked()
	sessionID := runtime.deps.Core.Snapshot.Session.ID
	conversationRevision := runtime.deps.Core.Snapshot.ConversationRevision
	runtime.deps.Core.ViewMu.Unlock()
	changes, err := runtime.boards.ApplyTasks(
		context.Background(), sessionID, tasks, asyncRuns, plan,
		conversationRevision, runtime.persistedSeq(sessionID), conversationRevision,
	)
	runtime.publishBoardResult(changes, err)
}

// SyncFromSources synchronizes the active session's Plan and subagent tree.
func (runtime *Runtime) SyncFromSources() {
	if runtime == nil || runtime.deps.Core == nil {
		return
	}
	runtime.deps.Core.ViewMu.RLock()
	sessionID := runtime.deps.Core.Snapshot.Session.ID
	runtime.deps.Core.ViewMu.RUnlock()
	runtime.SyncFromSourcesFor(sessionID)
}

// SyncFromSourcesFor projects one session's Plan and owned subagent nodes into
// that session's task scope.
func (runtime *Runtime) SyncFromSourcesFor(sessionID string) {
	if runtime == nil || runtime.deps.Core == nil || runtime.deps.Core.Deps.Runtime == nil {
		return
	}
	runtime.deps.Core.ViewMu.RLock()
	viewSessionID := runtime.deps.Core.Snapshot.Session.ID
	ownerSessionID := sessionID
	if ownerSessionID == "" {
		ownerSessionID = viewSessionID
	}
	plan := runtime.SessionActivePlanLocked(sessionID)
	tree := worktable.CloneSubAgentTreeForSync(runtime.deps.Core.Snapshot.Runtime.SubAgentTree)
	scope := sessionID
	if sessionID == "" || sessionID == viewSessionID {
		scope = ""
	}
	runtime.deps.Core.ViewMu.RUnlock()

	if plan != nil {
		var walk func([]protocol.PlanNode, string)
		walk = func(nodes []protocol.PlanNode, parentID string) {
			for _, node := range nodes {
				runtime.syncPlanNodeTask(scope, node, parentID)
				walk(node.Children, "plan:"+node.ID)
			}
		}
		walk(plan.Nodes, "")
	}
	var walkTree func([]dto.SubAgentTreeNode, string)
	walkTree = func(items []dto.SubAgentTreeNode, parentID string) {
		for _, node := range items {
			if node.ID == "" || node.ID == "main" {
				walkTree(node.Children, parentID)
				continue
			}
			if strings.TrimSpace(node.MainSessionID) != ownerSessionID {
				continue
			}
			runtime.syncSubagentTask(scope, node, parentID)
			walkTree(node.Children, node.ID)
		}
	}
	walkTree(tree, "")
}

// SessionActivePlanLocked returns the active or background session's Plan
// projection while the caller holds the view read lock.
func (runtime *Runtime) SessionActivePlanLocked(sessionID string) *protocol.PlanState {
	if runtime == nil || runtime.deps.Core == nil {
		return nil
	}
	if sessionID == runtime.deps.Core.Snapshot.Session.ID {
		return worktable.ClonePlanForSync(runtime.deps.Core.Snapshot.Runtime.Plan)
	}
	if runtime.deps.Tasks == nil {
		return nil
	}
	return taskcontext.ActivePlanFromStack(
		runtime.deps.Tasks.PlanStackFor(sessionID),
		runtime.deps.Tasks.ActivePlanIDFor(sessionID),
	)
}

func (runtime *Runtime) syncPlanNodeTask(sessionID string, node protocol.PlanNode, parentID string) {
	key := "plan:" + node.ID
	status := worktable.TaskStatusForNode(node.Status)
	identity := dto.ActorIdentity("main", runtime.deps.Core.Deps.Engine.SessionID())
	existing, found, err := runtime.deps.Core.Deps.Runtime.ResolveTaskByKeyFor(sessionID, key)
	if err != nil {
		return
	}
	if !found {
		spec := dto.TaskSpec{
			ID: key, Key: key, Phase: dto.TaskPhasePlan, Task: node.Label, Kind: "plan",
			SourceID: node.ID, Assignee: identity,
		}
		if parentID != "" {
			spec.Dependencies = []string{parentID}
		}
		_, _, _ = runtime.deps.Core.Deps.Runtime.TaskAddFor(sessionID, spec)
		return
	}
	if existing.Status != status {
		_, _ = runtime.deps.Core.Deps.Runtime.TaskSetStatusFor(sessionID, existing.ID, status, "node:"+node.Status.String())
	}
	if existing.Assignee == "" && identity != "" {
		_, _ = runtime.deps.Core.Deps.Runtime.TaskAttachParticipant(existing.ID, identity)
	}
}

func (runtime *Runtime) syncSubagentTask(sessionID string, node dto.SubAgentTreeNode, parentID string) {
	key := "subagent:" + node.ID
	status := worktable.TaskStatusForSubagent(node.Status)
	identity := dto.ActorIdentity("subagent", node.SessionID)
	existing, found, err := runtime.deps.Core.Deps.Runtime.ResolveTaskByKeyFor(sessionID, key)
	if err != nil {
		return
	}
	if !found {
		spec := subagentTaskSpecFor(node, parentID)
		created, _, _ := runtime.deps.Core.Deps.Runtime.TaskAddFor(sessionID, spec)
		_, _ = runtime.deps.Core.Deps.Runtime.TaskSetStatusFor(sessionID, created.ID, status, "subagent:"+node.Status.String())
		if identity != "" {
			_, _ = runtime.deps.Core.Deps.Runtime.TaskAttachParticipant(created.ID, identity)
		}
		return
	}
	if existing.Status != status {
		_, _ = runtime.deps.Core.Deps.Runtime.TaskSetStatusFor(sessionID, existing.ID, status, "subagent:"+node.Status.String())
	}
	if identity != "" {
		_, _ = runtime.deps.Core.Deps.Runtime.TaskAttachParticipant(existing.ID, identity)
	}
}

// subagentTaskSpecFor 把子代理树节点投影成 task spec。
//
// 单一构造点：同步路径与跨层用例共用它，Role（identicon seed）因此不会在
// 某一跳被漏掉；key/依赖的拼法也只在这里出现一次。
func subagentTaskSpecFor(node dto.SubAgentTreeNode, parentID string) dto.TaskSpec {
	key := "subagent:" + node.ID
	spec := dto.TaskSpec{
		ID: key, Key: key, Phase: dto.TaskPhaseSubagent, Task: node.Goal, Kind: "subagent",
		SourceID: node.ID, Role: node.Role,
	}
	if parentID != "" {
		spec.Dependencies = []string{"subagent:" + parentID}
	}
	return spec
}

// WorkItemForRecord maps one task record and fills Plan adjacency dependencies.
func (runtime *Runtime) WorkItemForRecord(record dto.TaskRecord, sessionID string) protocol.WorkItem {
	if runtime == nil || runtime.deps.Core == nil {
		return protocol.WorkItem{}
	}
	runtime.deps.Core.ViewMu.RLock()
	plan := runtime.SessionActivePlanLocked(sessionID)
	runtime.deps.Core.ViewMu.RUnlock()
	return WorkItemForRecord(record, plan, runtime.limits())
}

// TraceBlock returns the active session's provider-only WorkTable trace block.
func (runtime *Runtime) TraceBlock() string {
	return runtime.TraceBlockFor("")
}

// TraceBlockFor returns one session's unfinished task and async execution
// trace block without entering the shared write lock.
func (runtime *Runtime) TraceBlockFor(sessionID string) string {
	if runtime == nil || runtime.deps.Core == nil || runtime.deps.Core.Deps.Runtime == nil {
		return ""
	}
	runtime.deps.Core.ViewMu.RLock()
	viewID := runtime.deps.Core.Snapshot.Session.ID
	runtime.deps.Core.ViewMu.RUnlock()
	records := runtime.deps.Core.Deps.Runtime.TaskSnapshotFor(viewstate.TaskScope(sessionID, viewID))
	return BuildTraceBlock(TraceInputs{
		SessionID:     sessionID,
		ViewSessionID: viewID,
		Tasks:         records,
		AsyncRuns:     runtime.deps.Core.Deps.Runtime.AsyncRunsSnapshot(),
		TeamworkRuns:  switching.TeamworkJobCompletions(runtime.deps.Core.Deps.Runtime),
		Limits:        runtime.limits(),
	})
}

// RefreshSubagents updates the tree snapshot and synchronizes terminal tool
// records and task sources.
func (runtime *Runtime) RefreshSubagents() {
	if runtime == nil || runtime.deps.Core == nil || runtime.deps.Core.Deps.Engine == nil {
		return
	}
	tree := runtime.deps.Core.Deps.Engine.SubAgentTree()
	runtime.deps.Core.ViewMu.Lock()
	runtime.deps.Core.Snapshot.Runtime.SubAgentTree = tree
	runtime.deps.Core.ViewMu.Unlock()
	if runtime.deps.CloseTerminalSubagentToolRecords != nil {
		runtime.deps.CloseTerminalSubagentToolRecords(tree)
	}
	revision, sessionID := uint64(0), ""
	runtime.deps.Core.ViewMu.RLock()
	revision = runtime.deps.Core.Snapshot.ConversationRevision
	sessionID = runtime.deps.Core.Snapshot.Session.ID
	runtime.deps.Core.ViewMu.RUnlock()
	runtime.SyncFromSourcesFor(sessionID)
	tasks := runtime.deps.Core.Deps.Runtime.TaskSnapshot()
	changes, err := runtime.boards.ApplySubagents(
		context.Background(), sessionID, tree, tasks, revision, runtime.persistedSeq(sessionID), revision,
	)
	runtime.publishBoardResult(changes, err)
}

// RefreshFromSources synchronizes Plan/subagent sources and publishes the
// resulting WorkTable/task deltas.
func (runtime *Runtime) RefreshFromSources() {
	runtime.SyncFromSources()
	runtime.PublishTaskDeltas()
}

// StartLifecycleConsumers starts the WorkTable signal consumers once.
func (runtime *Runtime) StartLifecycleConsumers() {
	if runtime == nil || runtime.deps.Core == nil || runtime.deps.Core.Deps.Runtime == nil {
		return
	}
	if runtime.lifecycleStop == nil {
		runtime.lifecycleStop = make(chan struct{})
	}
	hostRuntime := runtime.deps.Core.Deps.Runtime
	NewLifecycle(LifecycleDeps{
		SubagentEvents:   hostRuntime.SubagentTreeEvents(),
		TaskChanges:      hostRuntime.TaskChangedChannel(),
		Stop:             runtime.lifecycleStop,
		RefreshSubagents: runtime.RefreshSubagents,
		TaskContext: func() (uint64, string, string) {
			runtime.deps.Core.ViewMu.RLock()
			defer runtime.deps.Core.ViewMu.RUnlock()
			return runtime.deps.Core.Snapshot.Revision, runtime.deps.Core.Snapshot.Chat.RequestID, runtime.deps.Core.Snapshot.Session.ID
		},
		PublishTaskChange: runtime.PublishTaskChanged,
		SafeCall:          runtime.SafeLifecycleCall,
		Async: AsyncConsumerDeps{
			AsyncEvents:          hostRuntime.AsyncRunEvents(),
			TeamworkEvents:       switching.TeamworkJobEvents(hostRuntime),
			TeamworkBoardEvents:  switching.TeamworkBoardEvents(hostRuntime),
			Refresh:              runtime.RefreshFromSources,
			RefreshTeamworkBoard: runtime.RefreshTeamworkBoard,
			TriggerAsync: func(triggered map[string]struct{}) int {
				if runtime.deps.AsyncTriggerEnabled != nil && !runtime.deps.AsyncTriggerEnabled() {
					return 0
				}
				if runtime.deps.TriggerAsync == nil {
					return 0
				}
				return runtime.deps.TriggerAsync(triggered)
			},
			TriggerTeamwork: func(triggered map[string]struct{}) int {
				if runtime.deps.AsyncTriggerEnabled != nil && !runtime.deps.AsyncTriggerEnabled() {
					return 0
				}
				if runtime.deps.TriggerTeamwork == nil {
					return 0
				}
				return runtime.deps.TriggerTeamwork(triggered)
			},
			ContinuationEvents: runtime.continuationEvents,
			TriggerContinuation: func(triggered map[string]struct{}, sessionID string) int {
				if runtime.deps.Continuation == nil {
					return 0
				}
				return runtime.deps.Continuation.TriggerGoalContinuations(sessionID, triggered)
			},
		},
	}).Start()
}

// StopLifecycleConsumers closes the lifecycle signals once.
func (runtime *Runtime) StopLifecycleConsumers() {
	if runtime == nil || runtime.lifecycleStop == nil {
		return
	}
	runtime.lifecycleOnce.Do(func() { close(runtime.lifecycleStop) })
}

// SafeLifecycleCall routes consumer panics to the lifecycle fault guard.
func (runtime *Runtime) SafeLifecycleCall(call func()) {
	defer func() {
		if recovered := recover(); recovered != nil && runtime.deps.HandleLifecycleFault != nil {
			runtime.deps.HandleLifecycleFault(recovered)
		}
	}()
	call()
}

// RefreshRuntimeProjection reruns the runtime projection and publishes every
// derived domain board. Full refreshes are reserved for explicit global
// reconciliation.
func (runtime *Runtime) RefreshRuntimeProjection() {
	runtime.refreshRuntimeProjection(true, true)
}

// refreshRuntimeProjection is the single runtime-projection implementation.
// Domain wakeups select only the boards whose source facts changed.
func (runtime *Runtime) refreshRuntimeProjection(includeTasks, includeTeamwork bool) {
	if runtime == nil || runtime.deps.Core == nil || runtime.deps.View == nil {
		return
	}
	projection := runtime.deps.View.CollectRuntimeProjection(context.Background())
	tasks := runtime.deps.Core.Deps.Runtime.TaskSnapshot()
	asyncRuns := runtime.AsyncRuns()
	runtime.deps.Core.ViewMu.Lock()
	runtime.deps.View.ApplyRuntimeProjectionLocked(projection)
	revision := runtime.deps.View.BumpLocked()
	requestID := runtime.deps.Core.Snapshot.Chat.RequestID
	sessionID := runtime.deps.Core.Snapshot.Session.ID
	conversationRevision := runtime.deps.Core.Snapshot.ConversationRevision
	plan := worktable.ClonePlanForSync(runtime.deps.Core.Snapshot.Runtime.Plan)
	teamwork := protocol.CloneTeamworkBoardView(runtime.deps.Core.Snapshot.Runtime.TeamworkBoard)
	runtime.deps.Core.ViewMu.Unlock()
	if runtime.deps.RuntimeSnapshot != nil {
		runtime.publishSessionEvent(event.EventRuntimeChanged, revision, requestID, sessionID, runtime.deps.RuntimeSnapshot())
	}
	if includeTasks {
		changes, err := runtime.boards.ApplyTasks(
			context.Background(), sessionID, tasks, asyncRuns, plan,
			conversationRevision, runtime.persistedSeq(sessionID), conversationRevision,
		)
		runtime.publishBoardResult(changes, err)
	}
	if includeTeamwork {
		changes, err := runtime.boards.ApplyTeamwork(
			context.Background(), sessionID, teamwork, conversationRevision,
			runtime.persistedSeq(sessionID), conversationRevision,
		)
		runtime.publishBoardResult(changes, err)
	}
}

// RefreshTeamworkBoard refreshes only the teamwork board after team_* facts.
func (runtime *Runtime) RefreshTeamworkBoard() {
	runtime.refreshRuntimeProjection(false, true)
}

// RefreshAfterTodoChange refreshes the runtime todo projection and only the
// Todo/Task boards after a direct todo status edit. Teamwork is not woken.
func (runtime *Runtime) RefreshAfterTodoChange() {
	runtime.refreshRuntimeProjection(true, false)
}

// AsyncRuns returns the host async execution projection.
func (runtime *Runtime) AsyncRuns() []dto.AsyncRunRecord {
	if runtime == nil || runtime.deps.Core == nil || runtime.deps.Core.Deps.Runtime == nil {
		return nil
	}
	return runtime.deps.Core.Deps.Runtime.AsyncRunsSnapshot()
}

func (runtime *Runtime) limits() worktable.Limits {
	if runtime == nil || runtime.deps.Limits == nil {
		return worktable.Limits{}
	}
	return runtime.deps.Limits()
}

func (runtime *Runtime) publishSessionEvent(kind event.EventKind, revision uint64, requestID, sessionID string, payload any) event.Event {
	if runtime == nil || runtime.deps.PublishSessionEvent == nil {
		return event.Event{}
	}
	return runtime.deps.PublishSessionEvent(kind, revision, requestID, sessionID, payload)
}

func (runtime *Runtime) publishBoardChanges(changes []protocol.BoardChanged) {
	if runtime == nil {
		return
	}
	revision := runtime.currentViewRevision()
	for _, change := range changes {
		if snapshot, err := runtime.boards.Snapshot(context.Background(), change.SessionID, change.Board); err == nil {
			runtime.mergeBoardSnapshot(snapshot)
		}
		if runtime.deps.PublishBoardChanged != nil {
			runtime.deps.PublishBoardChanged(revision, protocol.CloneBoardChanged(change))
		}
	}
}

// currentViewRevision returns the envelope revision expected by the frontend
// staleness filter. BoardChanged.Revision is local to one domain board and must
// not be reused here: its small sequence number would be mistaken for a stale
// view event after the first snapshot.
func (runtime *Runtime) currentViewRevision() uint64 {
	if runtime == nil || runtime.deps.Core == nil {
		return 0
	}
	runtime.deps.Core.ViewMu.RLock()
	defer runtime.deps.Core.ViewMu.RUnlock()
	return runtime.deps.Core.Snapshot.Revision
}

func (runtime *Runtime) publishBoardResult(changes []protocol.BoardChanged, err error) {
	if err != nil && !errors.Is(err, boardset.ErrBoardClosed) && runtime != nil && runtime.deps.HandleLifecycleFault != nil {
		runtime.deps.HandleLifecycleFault(err)
	}
	runtime.publishBoardChanges(changes)
}

func (runtime *Runtime) mergeBoardSnapshot(snapshot protocol.BoardSnapshot) {
	if runtime == nil || runtime.deps.Core == nil {
		return
	}
	runtime.deps.Core.ViewMu.Lock()
	boards := runtime.deps.Core.Snapshot.Runtime.Boards
	replaced := false
	for index := range boards {
		if boards[index].Board == snapshot.Board {
			boards[index] = protocol.CloneBoardSnapshot(snapshot)
			replaced = true
			break
		}
	}
	if !replaced {
		boards = append(boards, protocol.CloneBoardSnapshot(snapshot))
	}
	runtime.deps.Core.Snapshot.Runtime.Boards = boards
	runtime.deps.Core.ViewMu.Unlock()
}

// BoardsSnapshot returns the immutable domain-board set for one session. It is
// the cold snapshot source used by the frontend WorkTableView composition.
func (runtime *Runtime) BoardsSnapshot(sessionID string) []protocol.BoardSnapshot {
	if runtime == nil || runtime.boards == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	snapshots, err := runtime.boards.SnapshotAll(context.Background(), sessionID)
	if err != nil {
		return nil
	}
	return protocol.CloneBoardSnapshots(snapshots)
}
