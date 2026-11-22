package session

import (
	"sync"

	sessioncase "github.com/RedHuang-0622/seelex/application/session/state"
	switchworkspace "github.com/RedHuang-0622/seelex/application/workspace/switch"
	"github.com/RedHuang-0622/seelex/contract/protocol"
)

// AttachPreparationPort performs all potentially blocking target-session work
// before the shared view lock is taken.
type AttachPreparationPort interface {
	EnsureContent(sessionID string) error
	TargetRunning(sessionID string) bool
	Workspace(sessionID string) (*model.WorkspaceInfo, bool)
	BindProjectRootIfSafe(sessionID, rootPath string) bool
	SetWorkspaceWriteScope(workspaceID string)
	SetRuntimeWorkspace(sessionID, workspaceID string)
	SwitchTasks(sessionID string)
	RestoreSubagentAnchors(sessionID string)
	WorkspaceProjection() (switchworkspace.Projection, bool)
	StoredPermissionProfile(sessionID string) string
}

// AttachCommitPort mutates the shared snapshot while the view lock is held.
type AttachCommitPort interface {
	SessionTitle(sessionID string) string
	SetActive(sessionID string)
	Unit(sessionID string) *sessioncase.SessionUnit
	ApplyStoredPermissionProfile(sessionID, tier string)
	SetSessionChat(sessionID string, chat model.ChatState)
	MirrorActiveView()
	VisibleTask(sessionID string) *model.TaskState
	ActivePlan(sessionID string) *model.PlanState
	MirrorPlan(sessionID string, plan *model.PlanState)
	MirrorApprovals(sessionID string)
	ApplyWorkspace(workspace *model.WorkspaceInfo, projection switchworkspace.Projection)
	SystemPrompt() string
	PromptRoutesBySession() bool
	BumpRevision() uint64
	// ViewIsLatestLocked 是视图归属的 CAS 判据（调用方持有视图锁）：epoch 仍是当前
	// 最新的视图请求。放在 Commit 端口是因为它必须与 `SetActive`/`MirrorActiveView`
	// 落在同一临界区。
	ViewIsLatestLocked(epoch uint64) bool
}

// AttachPublishPort performs the post-lock publication and residency tail.
type AttachPublishPort interface {
	WriteSessionPrompt(sessionID string)
	WriteGlobalPrompt(prompt string)
	RefreshRuntime(sessionID string)
	PublishSnapshot(sessionID string, revision uint64)
	PublishRuntimeProjections()
	RefreshCatalog()
	TouchResident(sessionID string)
	TouchContent(sessionID string)
	// ViewIsLatest 是发布段的 CAS 判据（自己取视图锁）：CAS 通过之后、发布之前仍可能
	// 有更新的请求落笔，那时不该再把属于旧请求的快照推给前端。
	ViewIsLatest(epoch uint64) bool
}

// AttachDeps supplies the lock and consumer-owned ports for one hot attach.
type AttachDeps struct {
	Lock        sync.Locker
	Preparation AttachPreparationPort
	Commit      AttachCommitPort
	Publish     AttachPublishPort
}

// AttachApplication owns the current-session switch invariant used by hot
// attach, draft materialization and restore activation hosts.
type AttachApplication struct {
	deps AttachDeps
}

// NewAttach constructs the session attach use case.
func NewAttach(deps AttachDeps) *AttachApplication {
	return &AttachApplication{deps: deps}
}

// Attach points the current snapshot at one resident session. The caller does
// not hold the view lock.
//
// epoch 是本次切换领到的**全局视图序号**（`Resume` 在放掉过渡锁之前领）。提交段在视图锁
// 内做一次 CAS：若之后已经有人请求切到别处，本次挂载**不许动视图**——执行面的装载成果
// 照常留在驻留层，由 LRU/运行态规则决定去留，但屏幕归最后一次请求。返回值 0 表示
// 「已被更新的请求接管」，这不是失败。
func (application *AttachApplication) Attach(sessionID string, epoch uint64, snapshot *model.Snapshot) (uint64, error) {
	if err := application.deps.Preparation.EnsureContent(sessionID); err != nil {
		return 0, err
	}
	targetRunning := application.deps.Preparation.TargetRunning(sessionID)
	if !targetRunning {
		application.deps.Publish.WriteSessionPrompt(sessionID)
	}
	workspace, hasWorkspace := application.deps.Preparation.Workspace(sessionID)
	if hasWorkspace {
		if application.deps.Preparation.BindProjectRootIfSafe(sessionID, workspace.RootPath) {
			application.deps.Preparation.SetWorkspaceWriteScope(workspace.ID)
		}
		application.deps.Preparation.SetRuntimeWorkspace(sessionID, workspace.ID)
	}
	application.deps.Preparation.SwitchTasks(sessionID)
	application.deps.Preparation.RestoreSubagentAnchors(sessionID)
	workspaceProjection, hasWorkspaceProjection := application.deps.Preparation.WorkspaceProjection()
	storedProfile := application.deps.Preparation.StoredPermissionProfile(sessionID)

	application.deps.Lock.Lock()
	// 视图归属的 CAS：领号之后若已经有人请求切到别处，本次不许落笔。判据与落笔在
	// **同一临界区**——分开做就再开一次窗口（真正的倒灌就是从这里进来的）。
	if !application.deps.Commit.ViewIsLatestLocked(epoch) {
		application.deps.Lock.Unlock()
		return 0, nil
	}
	application.commitLocked(sessionID, storedProfile, workspace, hasWorkspace, workspaceProjection, hasWorkspaceProjection, snapshot)
	systemPrompt := application.deps.Commit.SystemPrompt()
	routedPrompt := application.deps.Commit.PromptRoutesBySession()
	revision := application.deps.Commit.BumpRevision()
	snapshot.Revision = revision
	application.deps.Lock.Unlock()

	// 发布段在锁外（会碰存储与磁盘），必须再判一次：CAS 通过之后、发布之前仍可能
	// 有更新的请求落笔，那时再推一张属于旧请求的快照，就是"视图对、推给前端的错"。
	if !application.deps.Publish.ViewIsLatest(epoch) {
		return revision, nil
	}

	if !targetRunning && !routedPrompt {
		application.deps.Publish.WriteGlobalPrompt(systemPrompt)
	}
	application.deps.Publish.RefreshRuntime(sessionID)
	application.deps.Publish.PublishSnapshot(sessionID, revision)
	application.deps.Publish.PublishRuntimeProjections()
	application.deps.Publish.RefreshCatalog()
	application.deps.Publish.TouchResident(sessionID)
	application.deps.Publish.TouchContent(sessionID)
	return revision, nil
}

func (application *AttachApplication) commitLocked(
	sessionID, storedProfile string,
	workspace *model.WorkspaceInfo,
	hasWorkspace bool,
	workspaceProjection switchworkspace.Projection,
	hasWorkspaceProjection bool,
	snapshot *model.Snapshot,
) {
	name := application.deps.Commit.SessionTitle(sessionID)
	snapshot.Session = model.SessionState{ID: sessionID, Name: name}
	application.deps.Commit.SetActive(sessionID)
	unit := application.deps.Commit.Unit(sessionID)
	application.deps.Commit.ApplyStoredPermissionProfile(sessionID, storedProfile)
	application.deps.Commit.SetSessionChat(sessionID, unit.ChatState())
	application.deps.Commit.MirrorActiveView()
	snapshot.Task = application.deps.Commit.VisibleTask(sessionID)
	plan := application.deps.Commit.ActivePlan(sessionID)
	application.deps.Commit.MirrorPlan(sessionID, plan)
	snapshot.Runtime.Plan = plan
	snapshot.Interaction = nil
	application.deps.Commit.MirrorApprovals(sessionID)
	if hasWorkspace {
		snapshot.CurrentWorkspace = workspace
		if hasWorkspaceProjection {
			application.deps.Commit.ApplyWorkspace(workspace, workspaceProjection)
		}
	}
}
