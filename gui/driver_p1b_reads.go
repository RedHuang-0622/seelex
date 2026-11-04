package gui

import (
	"context"
	"errors"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

type driverAccounts struct {
	view         *DriverView
	actions      port.AccountViewActions
	writeActions port.AccountActions
}

var _ port.Accounts = (*driverAccounts)(nil)

func (d *driverAccounts) sessionID() (string, error) {
	id := strings.TrimSpace(d.view.SessionID())
	if id == "" {
		return "", errors.New("GUI 账户：当前没有选中会话，无法路由到所属 sessiond")
	}
	return id, nil
}

func (d *driverAccounts) AddAccount(ctx context.Context, draft dto.AccountDraft) (dto.AccountAddResult, error) {
	if d.writeActions == nil {
		return dto.AccountAddResult{}, accountWriteUnwired("AddAccount")
	}
	id, err := d.sessionID()
	if err != nil {
		return dto.AccountAddResult{}, err
	}
	return d.writeActions.AddAccountFor(ctx, id, draft)
}

func (d *driverAccounts) AccountDetails(ctx context.Context, name string) (dto.AccountDetails, error) {
	if d.writeActions == nil {
		return dto.AccountDetails{}, accountWriteUnwired("AccountDetails")
	}
	id, err := d.sessionID()
	if err != nil {
		return dto.AccountDetails{}, err
	}
	return d.writeActions.AccountDetailsFor(ctx, id, name)
}

func (d *driverAccounts) UpdateAccount(ctx context.Context, update dto.AccountUpdate) (dto.AccountDetails, error) {
	if d.writeActions == nil {
		return dto.AccountDetails{}, accountWriteUnwired("UpdateAccount")
	}
	id, err := d.sessionID()
	if err != nil {
		return dto.AccountDetails{}, err
	}
	return d.writeActions.UpdateAccountFor(ctx, id, update)
}

func (d *driverAccounts) DeleteAccount(ctx context.Context, name string) (dto.AccountDetails, error) {
	if d.writeActions == nil {
		return dto.AccountDetails{}, accountWriteUnwired("DeleteAccount")
	}
	id, err := d.sessionID()
	if err != nil {
		return dto.AccountDetails{}, err
	}
	return d.writeActions.DeleteAccountFor(ctx, id, name)
}

func (d *driverAccounts) AccountBalance(ctx context.Context, name string) (dto.AccountBalance, error) {
	sessionID, err := d.sessionID()
	if err != nil {
		return dto.AccountBalance{}, err
	}
	return d.actions.AccountBalanceFor(ctx, sessionID, name)
}

func (d *driverAccounts) SelectAccount(ctx context.Context, name string) error {
	sessionID, err := d.sessionID()
	if err != nil {
		return err
	}
	return d.actions.SelectAccountFor(ctx, sessionID, name)
}

func (d *driverAccounts) SetAccountWindow(ctx context.Context, name string, window int) (int, error) {
	if d.writeActions == nil {
		return 0, accountWriteUnwired("SetAccountWindow")
	}
	id, err := d.sessionID()
	if err != nil {
		return 0, err
	}
	return d.writeActions.SetAccountWindowFor(ctx, id, name, window)
}

func accountWriteUnwired(method string) error {
	return &UnwiredError{
		Grid:   "账户写面（" + method + "）｜port.Accounts",
		Reason: "P1 只搬施工表列出的 list/select/balance；details 与增改删/窗口写入不在本批，后两者必须与凭据边界和板侧审计一起落地",
	}
}

type driverWorkspaceCatalog struct {
	view         *DriverView
	actions      port.WorkspaceReadActions
	writeActions port.WorkspaceWriteActions
}

var _ port.WorkspaceCatalog = (*driverWorkspaceCatalog)(nil)

func (d *driverWorkspaceCatalog) sessionID() (string, error) {
	id := strings.TrimSpace(d.view.SessionID())
	if id == "" {
		return "", errors.New("GUI 工作区：当前没有选中会话，无法路由到所属 sessiond")
	}
	return id, nil
}

func (d *driverWorkspaceCatalog) WorkspaceEnvironments(
	ctx context.Context,
	projectID string,
) ([]protocol.WorkspaceEnvironmentInfo, string, error) {
	sessionID, err := d.sessionID()
	if err != nil {
		return nil, "", err
	}
	return d.actions.WorkspaceEnvironmentsFor(ctx, sessionID, projectID)
}

func (d *driverWorkspaceCatalog) SetWorkspaceEnvironment(
	ctx context.Context, projectID, name string, change protocol.WorkspaceEnvironmentChange,
) (protocol.WorkspaceEnvironmentInfo, error) {
	sessionID, err := d.sessionID()
	if err != nil {
		return protocol.WorkspaceEnvironmentInfo{}, err
	}
	return d.writeActions.SetWorkspaceEnvironmentFor(ctx, sessionID, projectID, name, change)
}

func (d *driverWorkspaceCatalog) DeleteWorkspaceEnvironment(ctx context.Context, projectID, name string) error {
	sessionID, err := d.sessionID()
	if err != nil {
		return err
	}
	return d.writeActions.DeleteWorkspaceEnvironmentFor(ctx, sessionID, projectID, name)
}

func (d *driverWorkspaceCatalog) SetDefaultWorkspaceEnvironment(ctx context.Context, projectID, name string) error {
	sessionID, err := d.sessionID()
	if err != nil {
		return err
	}
	return d.writeActions.SetDefaultWorkspaceEnvironmentFor(ctx, sessionID, projectID, name)
}

func (d *driverWorkspaceCatalog) WorkspaceGitRepos(ctx context.Context) (dto.GitReposResult, error) {
	sessionID, err := d.sessionID()
	if err != nil {
		return dto.GitReposResult{}, err
	}
	return d.actions.WorkspaceGitReposFor(ctx, sessionID)
}

func (d *driverWorkspaceCatalog) GitLog(ctx context.Context, repo string, limit int) (dto.GitLogResult, error) {
	sessionID, err := d.sessionID()
	if err != nil {
		return dto.GitLogResult{}, err
	}
	return d.actions.GitLogFor(ctx, sessionID, repo, limit)
}

func (d *driverWorkspaceCatalog) Changes(ctx context.Context, repo string, limit int) (dto.WorkspaceChangesResult, error) {
	sessionID, err := d.sessionID()
	if err != nil {
		return dto.WorkspaceChangesResult{}, err
	}
	return d.actions.WorkspaceChangesFor(ctx, sessionID, repo, limit)
}

func (d *driverWorkspaceCatalog) Diff(
	ctx context.Context,
	repo string,
	query dto.WorkspaceDiffQuery,
) (dto.WorkspaceDiffResult, error) {
	sessionID, err := d.sessionID()
	if err != nil {
		return dto.WorkspaceDiffResult{}, err
	}
	return d.actions.WorkspaceDiffFor(ctx, sessionID, repo, query)
}

func (d *driverWorkspaceCatalog) CommitDetail(
	ctx context.Context,
	repo, hash string,
	limit int,
) (dto.GitCommitDetail, error) {
	sessionID, err := d.sessionID()
	if err != nil {
		return dto.GitCommitDetail{}, err
	}
	return d.actions.WorkspaceCommitDetailFor(ctx, sessionID, repo, hash, limit)
}

func (d *driverWorkspaceCatalog) CommitFileContent(
	ctx context.Context,
	repo, hash, relPath string,
	limit int64,
) (dto.FileContent, error) {
	sessionID, err := d.sessionID()
	if err != nil {
		return dto.FileContent{}, err
	}
	return d.actions.WorkspaceCommitFileContentFor(ctx, sessionID, repo, hash, relPath, limit)
}

func (d *driverWorkspaceCatalog) CreateWorkspaces(
	ctx context.Context,
	requests []dto.WorkspaceCreateRequest,
) (dto.WorkspaceCreateBatchResult, error) {
	sessionID, err := d.sessionID()
	if err != nil {
		return dto.WorkspaceCreateBatchResult{}, err
	}
	return d.writeActions.CreateWorkspacesFor(ctx, sessionID, requests)
}

func workspaceWriteUnwired(method string) error {
	return &UnwiredError{
		Grid:   "工作区写面（" + method + "）｜port.WorkspaceCatalog/WorkspaceActions",
		Reason: "P1 只接 workspace.read；会改项目/环境/工作区文件的方法属于 P4 受限搬，必须带权限档校验与板侧审计",
	}
}
