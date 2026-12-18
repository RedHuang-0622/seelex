package headless

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// driverWorkspace routes the headless compatibility RPC shape to the
// session-scoped board workspace port. The session key is frontend-local view
// state; the board remains the owner of workspace lookup, validation and audit.
type driverWorkspace struct {
	view      *DriverView
	actions   port.WorkspaceWriteActions
	reads     port.WorkspaceReadActions
	lifecycle port.SessionLifecycle
}

func (workspace *driverWorkspace) sessionID() (string, error) {
	if workspace == nil || workspace.view == nil {
		return "", errors.New("headless: workspace view is not assembled")
	}
	id := strings.TrimSpace(workspace.view.SessionID())
	if id == "" {
		return "", errors.New("headless: workspace 命令前必须先选中会话")
	}
	return id, nil
}

func (workspace *driverWorkspace) CreateWorkspace(name, rootPath, gitRemote string) error {
	id, err := workspace.sessionID()
	if err != nil {
		return err
	}
	before := workspace.catalog(id)
	if workspace.lifecycle != nil && !workspace.isDraft(id) {
		id, err = workspace.newWorkspaceSession("Workspace session")
		if err != nil {
			return err
		}
	}
	if err := workspace.actions.CreateWorkspaceFor(context.Background(), id, name, rootPath, gitRemote); err != nil {
		return err
	}
	return workspace.selectFreshBinding(id, before, "", "", rootPath)
}

func (workspace *driverWorkspace) BindWorkspace(workspaceID string) error {
	id, err := workspace.sessionID()
	if err != nil {
		return err
	}
	before := workspace.catalog(id)
	if workspace.lifecycle != nil && !workspace.isDraft(id) &&
		(before.CurrentWorkspace == nil || before.CurrentWorkspace.ID != workspaceID) {
		id, err = workspace.newWorkspaceSession("Workspace session")
		if err != nil {
			return err
		}
		before = workspace.catalog(id)
	}
	if err := workspace.actions.BindWorkspaceFor(context.Background(), id, workspaceID); err != nil {
		return err
	}
	return workspace.selectFreshBinding(id, before, workspaceID, "", "")
}

func (workspace *driverWorkspace) isDraft(sessionID string) bool {
	if workspace == nil || workspace.view == nil || workspace.view.reads == nil {
		return false
	}
	snapshot, err := workspace.view.reads.Snapshot(context.Background(), sessionID, 0)
	if err != nil || len(snapshot.View) == 0 {
		return false
	}
	var projected application.Snapshot
	if json.Unmarshal(snapshot.View, &projected) != nil {
		return false
	}
	return projected.Session.Draft
}

func (workspace *driverWorkspace) newWorkspaceSession(title string) (string, error) {
	sessionID, err := newHeadlessSessionID()
	if err != nil {
		return "", err
	}
	receipt, err := workspace.lifecycle.CreateSession(context.Background(), port.CreateSessionRequest{
		SessionID: sessionID, Title: title,
	})
	if err != nil {
		return "", err
	}
	if !receipt.Created {
		return "", errors.New("headless: workspace session.create was not accepted")
	}
	if _, err := workspace.lifecycle.ResumeSession(context.Background(), sessionID); err != nil {
		return "", err
	}
	workspace.view.Select(sessionID)
	return sessionID, nil
}

func (workspace *driverWorkspace) UnbindWorkspace() error {
	id, err := workspace.sessionID()
	if err != nil {
		return err
	}
	return workspace.actions.UnbindWorkspaceFor(context.Background(), id)
}

func (workspace *driverWorkspace) catalog(sessionID string) port.WorkspaceCatalogSnapshot {
	if workspace == nil || workspace.reads == nil {
		return port.WorkspaceCatalogSnapshot{}
	}
	snapshot, err := workspace.reads.WorkspaceCatalogFor(context.Background(), sessionID)
	if err != nil {
		return port.WorkspaceCatalogSnapshot{}
	}
	return snapshot
}

// selectFreshBinding follows the one session created by a non-draft project
// switch. The workspace owner remains authoritative; this adapter only turns
// the before/after binding delta into the frontend's view selection. Ambiguous
// deltas do not move the view.
func (workspace *driverWorkspace) selectFreshBinding(
	executorID string,
	before port.WorkspaceCatalogSnapshot,
	workspaceID, workspaceName, rootPath string,
) error {
	if workspace == nil || workspace.reads == nil {
		return nil
	}
	after, err := workspace.reads.WorkspaceCatalogFor(context.Background(), executorID)
	if err != nil {
		return err
	}
	if workspaceID == "" {
		for _, item := range after.Workspaces {
			existed := false
			for _, prior := range before.Workspaces {
				if prior.ID == item.ID {
					existed = true
					break
				}
			}
			if existed {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(item.RootPath), strings.TrimSpace(rootPath)) &&
				(workspaceName == "" || item.Name == workspaceName) {
				workspaceID = item.ID
				break
			}
		}
	}
	if workspaceID == "" {
		return nil
	}
	fresh := make([]string, 0, 1)
	for sessionID, boundWorkspaceID := range after.SessionWorkspaces {
		if sessionID == executorID || boundWorkspaceID != workspaceID {
			continue
		}
		if _, existed := before.SessionWorkspaces[sessionID]; existed {
			continue
		}
		fresh = append(fresh, sessionID)
	}
	if len(fresh) == 1 {
		workspace.view.Select(fresh[0])
	}
	return nil
}

// driverToolRecords routes the headless tool-record read/switch surface to the
// session-scoped board port.
type driverToolRecords struct {
	view    *DriverView
	actions port.ToolRecordActions
}

type driverWorkspaceRead struct {
	view    *DriverView
	actions port.WorkspaceReadActions
	writes  port.WorkspaceWriteActions
}

func (workspace *driverWorkspaceRead) sessionID() (string, error) {
	if workspace == nil || workspace.view == nil {
		return "", errors.New("headless: workspace read view is not assembled")
	}
	id := strings.TrimSpace(workspace.view.SessionID())
	if id == "" {
		return "", errors.New("headless: workspace read requires a selected session")
	}
	return id, nil
}

func (workspace *driverWorkspaceRead) WorkspaceGitRepos(ctx context.Context) (dto.GitReposResult, error) {
	sessionID, err := workspace.sessionID()
	if err != nil {
		return dto.GitReposResult{}, err
	}
	return workspace.actions.WorkspaceGitReposFor(ctx, sessionID)
}

func (workspace *driverWorkspaceRead) GitLog(ctx context.Context, repo string, limit int) (dto.GitLogResult, error) {
	sessionID, err := workspace.sessionID()
	if err != nil {
		return dto.GitLogResult{}, err
	}
	return workspace.actions.GitLogFor(ctx, sessionID, repo, limit)
}

func (workspace *driverWorkspaceRead) WorkspaceChanges(ctx context.Context, repo string, limit int) (dto.WorkspaceChangesResult, error) {
	sessionID, err := workspace.sessionID()
	if err != nil {
		return dto.WorkspaceChangesResult{}, err
	}
	return workspace.actions.WorkspaceChangesFor(ctx, sessionID, repo, limit)
}

func (workspace *driverWorkspaceRead) WorkspaceCommitDetail(ctx context.Context, repo, hash string, limit int) (dto.GitCommitDetail, error) {
	sessionID, err := workspace.sessionID()
	if err != nil {
		return dto.GitCommitDetail{}, err
	}
	return workspace.actions.WorkspaceCommitDetailFor(ctx, sessionID, repo, hash, limit)
}

func (workspace *driverWorkspaceRead) WorkspaceCommitFileContent(ctx context.Context, repo, hash, relPath string, limit int64) (dto.FileContent, error) {
	sessionID, err := workspace.sessionID()
	if err != nil {
		return dto.FileContent{}, err
	}
	return workspace.actions.WorkspaceCommitFileContentFor(ctx, sessionID, repo, hash, relPath, limit)
}

func (workspace *driverWorkspaceRead) WorkspaceTree(ctx context.Context, relPath string, depth int) (dto.TreeListing, error) {
	sessionID, err := workspace.sessionID()
	if err != nil {
		return dto.TreeListing{}, err
	}
	if workspace.writes == nil {
		return dto.TreeListing{}, errors.New("headless: workspace tree requires workspace.write")
	}
	return workspace.writes.WorkspaceTreeFor(ctx, sessionID, relPath, depth)
}

func (workspace *driverWorkspaceRead) WorkspaceFileContent(ctx context.Context, relPath string, limit int64) (dto.FileContent, error) {
	sessionID, err := workspace.sessionID()
	if err != nil {
		return dto.FileContent{}, err
	}
	if workspace.writes == nil {
		return dto.FileContent{}, errors.New("headless: workspace file requires workspace.write")
	}
	return workspace.writes.WorkspaceFileContentFor(ctx, sessionID, relPath, limit)
}

var _ WorkspaceReader = (*driverWorkspaceRead)(nil)

type driverScheduledTasks struct {
	view    *DriverView
	actions port.ScheduledTaskActions
}

func (tasks *driverScheduledTasks) sessionID() (string, error) {
	if tasks == nil || tasks.view == nil {
		return "", errors.New("headless: scheduled task view is not assembled")
	}
	id := strings.TrimSpace(tasks.view.SessionID())
	if id == "" {
		return "", errors.New("headless: scheduled task command requires a selected session")
	}
	return id, nil
}

func (tasks *driverScheduledTasks) ListScheduledTasks(ctx context.Context) ([]dto.ScheduledTaskStatus, error) {
	sessionID, err := tasks.sessionID()
	if err != nil {
		return nil, err
	}
	return tasks.actions.ListScheduledTasksFor(ctx, sessionID)
}

func (tasks *driverScheduledTasks) ScheduleTask(ctx context.Context, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error) {
	sessionID, err := tasks.sessionID()
	if err != nil {
		return nil, err
	}
	return tasks.actions.ScheduleTaskFor(ctx, sessionID, spec)
}

func (tasks *driverScheduledTasks) UpdateScheduledTask(ctx context.Context, id string, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error) {
	sessionID, err := tasks.sessionID()
	if err != nil {
		return nil, err
	}
	return tasks.actions.UpdateScheduledTaskFor(ctx, sessionID, id, spec)
}

func (tasks *driverScheduledTasks) CancelScheduledTask(ctx context.Context, id string) error {
	sessionID, err := tasks.sessionID()
	if err != nil {
		return err
	}
	return tasks.actions.CancelScheduledTaskFor(ctx, sessionID, id)
}

var _ ScheduledTaskController = (*driverScheduledTasks)(nil)

func (records *driverToolRecords) sessionID() (string, error) {
	if records == nil || records.view == nil {
		return "", errors.New("headless: tool-record view is not assembled")
	}
	id := strings.TrimSpace(records.view.SessionID())
	if id == "" {
		return "", errors.New("headless: tool-record 命令前必须先选中会话")
	}
	return id, nil
}

func (records *driverToolRecords) Board() application.ToolRecordBoard {
	id, err := records.sessionID()
	if err != nil {
		return application.ToolRecordBoard{}
	}
	board, err := records.actions.ToolRecordBoardFor(context.Background(), id)
	if err != nil {
		return application.ToolRecordBoard{}
	}
	return board
}

func (records *driverToolRecords) SetEnabled(enabled bool) (bool, error) {
	id, err := records.sessionID()
	if err != nil {
		return false, err
	}
	return records.actions.SetToolRecordEnabledFor(context.Background(), id, enabled)
}

var (
	_ WorkspaceSwitcher    = (*driverWorkspace)(nil)
	_ ToolRecordController = (*driverToolRecords)(nil)
)

// driverPolicy routes policy writes to the explicit view session. Policy
// validation remains in the application owner; this adapter only supplies the
// session identity that the split protocol requires.
type driverPolicy struct {
	view    *DriverView
	actions port.SwitchActions
}

func (policy *driverPolicy) SetPermissionProfile(profile string) (string, error) {
	if policy == nil || policy.view == nil {
		return "", errors.New("headless: policy view is not assembled")
	}
	sessionID := strings.TrimSpace(policy.view.SessionID())
	if sessionID == "" {
		return "", errors.New("headless: policy command requires a selected session")
	}
	return policy.actions.SetPermissionProfileFor(context.Background(), sessionID, profile)
}

func (policy *driverPolicy) SetAllowDesktop(on bool) (bool, error) {
	if policy == nil || policy.view == nil {
		return false, errors.New("headless: policy view is not assembled")
	}
	sessionID := strings.TrimSpace(policy.view.SessionID())
	if sessionID == "" {
		return false, errors.New("headless: policy command requires a selected session")
	}
	return policy.actions.SetAllowDesktopFor(context.Background(), sessionID, on)
}

func (policy *driverPolicy) SetAllowNet(on bool) (bool, error) {
	if policy == nil || policy.view == nil {
		return false, errors.New("headless: policy view is not assembled")
	}
	sessionID := strings.TrimSpace(policy.view.SessionID())
	if sessionID == "" {
		return false, errors.New("headless: policy command requires a selected session")
	}
	return policy.actions.SetAllowNetFor(context.Background(), sessionID, on)
}

func (policy *driverPolicy) SwitchPlugin(ctx context.Context, name string) error {
	if policy == nil || policy.view == nil {
		return errors.New("headless: policy view is not assembled")
	}
	sessionID := strings.TrimSpace(policy.view.SessionID())
	if sessionID == "" {
		return errors.New("headless: plugin switch requires a selected session")
	}
	return policy.actions.SwitchPluginFor(ctx, sessionID, name)
}

var _ PermissionProfileSwitcher = (*driverPolicy)(nil)
