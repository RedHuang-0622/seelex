package hubclient

import (
	"context"
	"fmt"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

var (
	_ port.ToolRecordActions    = (*Client)(nil)
	_ port.ReferenceActions     = (*Client)(nil)
	_ port.RoleSessionActions   = (*Client)(nil)
	_ port.AccountViewActions   = (*Client)(nil)
	_ port.WorkspaceReadActions = (*Client)(nil)
)

func (c *Client) ToolRecordBoardFor(ctx context.Context, sessionID string) (protocol.ToolRecordBoard, error) {
	result, err := c.toolRecord(ctx, sessionID, contracthub.ToolRecordOpBoard, false)
	if err != nil {
		return protocol.ToolRecordBoard{}, err
	}
	if result.Board == nil {
		return protocol.ToolRecordBoard{}, fmt.Errorf("tool_record.board 回执缺少 board")
	}
	return *result.Board, nil
}

func (c *Client) ToolRecordEnabledFor(ctx context.Context, sessionID string) (bool, error) {
	result, err := c.toolRecord(ctx, sessionID, contracthub.ToolRecordOpEnabled, false)
	return result.Enabled, err
}

func (c *Client) SetToolRecordEnabledFor(ctx context.Context, sessionID string, enabled bool) (bool, error) {
	result, err := c.toolRecord(ctx, sessionID, contracthub.ToolRecordOpSetEnabled, enabled)
	return result.Enabled, err
}

func (c *Client) toolRecord(ctx context.Context, sessionID, op string, enabled bool) (contracthub.ToolRecordResult, error) {
	params := contracthub.ToolRecordParams{SessionID: sessionID, Op: op, Enabled: enabled}
	if err := params.Validate(); err != nil {
		return contracthub.ToolRecordResult{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodToolRecordBoard, params)
	if err != nil {
		return contracthub.ToolRecordResult{}, err
	}
	var result contracthub.ToolRecordResult
	if err := reply.DecodeResult(&result); err != nil {
		return contracthub.ToolRecordResult{}, fmt.Errorf("tool_record.board 回执解码: %w", err)
	}
	return result, nil
}

func (c *Client) ToolResultContentFor(
	ctx context.Context,
	sessionID, resultRef string,
	offset, limit int,
) (protocol.ToolResultPage, error) {
	params := contracthub.ReferenceToolResultParams{
		SessionID: sessionID, ResultRef: resultRef, Offset: offset, Limit: limit,
	}
	if err := params.Validate(); err != nil {
		return protocol.ToolResultPage{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodReferenceResult, params)
	if err != nil {
		return protocol.ToolResultPage{}, err
	}
	var result protocol.ToolResultPage
	if err := reply.DecodeResult(&result); err != nil {
		return protocol.ToolResultPage{}, fmt.Errorf("reference.tool_result 回执解码: %w", err)
	}
	return result, nil
}

func (c *Client) RoleSnapshotFor(
	ctx context.Context,
	mainSessionID, roleName, roleSessionID string,
) (dto.RoleSnapshot, error) {
	params := contracthub.RoleSessionReadParams{
		MainSessionID: mainSessionID,
		RoleName:      roleName,
		RoleSessionID: roleSessionID,
	}
	if err := params.Validate(); err != nil {
		return dto.RoleSnapshot{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodRoleSessionRead, params)
	if err != nil {
		return dto.RoleSnapshot{}, err
	}
	var result dto.RoleSnapshot
	if err := reply.DecodeResult(&result); err != nil {
		return dto.RoleSnapshot{}, fmt.Errorf("role_session.read 回执解码: %w", err)
	}
	return result, nil
}

func (c *Client) ListAccountsFor(ctx context.Context, sessionID string) ([]protocol.AccountInfo, error) {
	params := contracthub.AccountRouteParams{SessionID: sessionID}
	if err := params.Validate(); err != nil {
		return nil, err
	}
	reply, err := c.call(ctx, contracthub.MethodAccountList, params)
	if err != nil {
		return nil, err
	}
	var result contracthub.AccountListResult
	if err := reply.DecodeResult(&result); err != nil {
		return nil, fmt.Errorf("account.list 回执解码: %w", err)
	}
	return result.Accounts, nil
}

func (c *Client) AccountBalanceFor(ctx context.Context, sessionID, name string) (dto.AccountBalance, error) {
	params := contracthub.AccountRefParams{SessionID: sessionID, Name: name}
	if err := params.Validate(); err != nil {
		return dto.AccountBalance{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodAccountBalance, params)
	if err != nil {
		return dto.AccountBalance{}, err
	}
	var result dto.AccountBalance
	if err := reply.DecodeResult(&result); err != nil {
		return dto.AccountBalance{}, fmt.Errorf("account.balance 回执解码: %w", err)
	}
	return result, nil
}

func (c *Client) SelectAccountFor(ctx context.Context, sessionID, name string) error {
	params := contracthub.AccountRefParams{SessionID: sessionID, Name: name}
	if err := params.Validate(); err != nil {
		return err
	}
	reply, err := c.call(ctx, contracthub.MethodAccountSelect, params)
	if err != nil {
		return err
	}
	var result contracthub.AccountSelectResult
	if err := reply.DecodeResult(&result); err != nil {
		return fmt.Errorf("account.select 回执解码: %w", err)
	}
	if !result.Selected {
		return fmt.Errorf("account.select 未被宿主确认: %q", result.Name)
	}
	return nil
}

func (c *Client) WorkspaceEnvironmentsFor(
	ctx context.Context,
	sessionID, projectID string,
) ([]protocol.WorkspaceEnvironmentInfo, string, error) {
	result, err := c.workspaceRead(ctx, contracthub.WorkspaceReadParams{
		SessionID: sessionID, Op: contracthub.WorkspaceReadOpEnvs, ProjectID: projectID,
	})
	return result.Environments, result.DefaultEnvironment, err
}

func (c *Client) WorkspaceCatalogFor(ctx context.Context, sessionID string) (port.WorkspaceCatalogSnapshot, error) {
	result, err := c.workspaceRead(ctx, contracthub.WorkspaceReadParams{
		SessionID: sessionID, Op: contracthub.WorkspaceReadOpCatalog,
	})
	if err != nil {
		return port.WorkspaceCatalogSnapshot{}, err
	}
	return port.WorkspaceCatalogSnapshot{
		Workspaces:        result.Workspaces,
		SessionWorkspaces: result.SessionWorkspaces,
		CurrentWorkspace:  result.CurrentWorkspace,
	}, nil
}

func (c *Client) WorkspaceGitReposFor(ctx context.Context, sessionID string) (dto.GitReposResult, error) {
	result, err := c.workspaceRead(ctx, contracthub.WorkspaceReadParams{
		SessionID: sessionID, Op: contracthub.WorkspaceReadOpRepos,
	})
	if err != nil {
		return dto.GitReposResult{}, err
	}
	if result.Repos == nil {
		return dto.GitReposResult{}, fmt.Errorf("workspace.read(op=repos) 回执缺少 repos")
	}
	return *result.Repos, nil
}

func (c *Client) GitLogFor(ctx context.Context, sessionID, repo string, limit int) (dto.GitLogResult, error) {
	result, err := c.workspaceRead(ctx, contracthub.WorkspaceReadParams{
		SessionID: sessionID, Op: contracthub.WorkspaceReadOpGitLog, Repo: repo, Limit: int64(limit),
	})
	if err != nil {
		return dto.GitLogResult{}, err
	}
	if result.GitLog == nil {
		return dto.GitLogResult{}, fmt.Errorf("workspace.read(op=git_log) 回执缺少 git_log")
	}
	return *result.GitLog, nil
}

func (c *Client) WorkspaceChangesFor(
	ctx context.Context,
	sessionID, repo string,
	limit int,
) (dto.WorkspaceChangesResult, error) {
	result, err := c.workspaceRead(ctx, contracthub.WorkspaceReadParams{
		SessionID: sessionID, Op: contracthub.WorkspaceReadOpChanges, Repo: repo, Limit: int64(limit),
	})
	if err != nil {
		return dto.WorkspaceChangesResult{}, err
	}
	if result.Changes == nil {
		return dto.WorkspaceChangesResult{}, fmt.Errorf("workspace.read(op=changes) 回执缺少 changes")
	}
	return *result.Changes, nil
}

func (c *Client) WorkspaceDiffFor(
	ctx context.Context,
	sessionID, repo string,
	query dto.WorkspaceDiffQuery,
) (dto.WorkspaceDiffResult, error) {
	result, err := c.workspaceRead(ctx, contracthub.WorkspaceReadParams{
		SessionID: sessionID, Op: contracthub.WorkspaceReadOpDiff, Repo: repo, Diff: query,
	})
	if err != nil {
		return dto.WorkspaceDiffResult{}, err
	}
	if result.Diff == nil {
		return dto.WorkspaceDiffResult{}, fmt.Errorf("workspace.read(op=diff) 回执缺少 diff")
	}
	return *result.Diff, nil
}

func (c *Client) WorkspaceCommitDetailFor(
	ctx context.Context,
	sessionID, repo, hash string,
	limit int,
) (dto.GitCommitDetail, error) {
	result, err := c.workspaceRead(ctx, contracthub.WorkspaceReadParams{
		SessionID: sessionID, Op: contracthub.WorkspaceReadOpCommit,
		Repo: repo, Hash: hash, Limit: int64(limit),
	})
	if err != nil {
		return dto.GitCommitDetail{}, err
	}
	if result.Commit == nil {
		return dto.GitCommitDetail{}, fmt.Errorf("workspace.read(op=commit) 回执缺少 commit")
	}
	return *result.Commit, nil
}

func (c *Client) WorkspaceCommitFileContentFor(
	ctx context.Context,
	sessionID, repo, hash, relPath string,
	limit int64,
) (dto.FileContent, error) {
	result, err := c.workspaceRead(ctx, contracthub.WorkspaceReadParams{
		SessionID: sessionID, Op: contracthub.WorkspaceReadOpFile,
		Repo: repo, Hash: hash, RelPath: relPath, Limit: limit,
	})
	if err != nil {
		return dto.FileContent{}, err
	}
	if result.File == nil {
		return dto.FileContent{}, fmt.Errorf("workspace.read(op=file, commit) 回执缺少 file")
	}
	return *result.File, nil
}

func (c *Client) workspaceRead(ctx context.Context, params contracthub.WorkspaceReadParams) (contracthub.WorkspaceReadResult, error) {
	if err := params.Validate(); err != nil {
		return contracthub.WorkspaceReadResult{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodWorkspaceRead, params)
	if err != nil {
		return contracthub.WorkspaceReadResult{}, err
	}
	var result contracthub.WorkspaceReadResult
	if err := reply.DecodeResult(&result); err != nil {
		return contracthub.WorkspaceReadResult{}, fmt.Errorf("workspace.read 回执解码: %w", err)
	}
	return result, nil
}
