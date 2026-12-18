package port

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// ToolRecordActions binds the ToolRecords port to the frontend's current view
// session so the board can route it to the sessiond owner.
type ToolRecordActions interface {
	ToolRecordBoardFor(ctx context.Context, sessionID string) (protocol.ToolRecordBoard, error)
	ToolRecordEnabledFor(ctx context.Context, sessionID string) (bool, error)
	SetToolRecordEnabledFor(ctx context.Context, sessionID string, enabled bool) (bool, error)
}

// ReferenceActions is the session-routed shape behind References.
type ReferenceActions interface {
	ToolResultContentFor(ctx context.Context, sessionID, resultRef string, offset, limit int) (protocol.ToolResultPage, error)
}

// RoleSessionActions is the explicit session-routed shape behind RoleSessionReader.
type RoleSessionActions interface {
	RoleSnapshotFor(ctx context.Context, mainSessionID, roleName, roleSessionID string) (dto.RoleSnapshot, error)
}

// AccountViewActions is the session-routed account read/select face. It does
// not expose account mutation: Add/Update/Delete remain behind the restricted
// write batch, where credential handling and board audit are settled together.
type AccountViewActions interface {
	ListAccountsFor(ctx context.Context, sessionID string) ([]protocol.AccountInfo, error)
	AccountBalanceFor(ctx context.Context, sessionID, name string) (dto.AccountBalance, error)
	SelectAccountFor(ctx context.Context, sessionID, name string) error
}

// WorkspaceReadActions is the session-routed, read-only workspace face.
// Environment/project writes stay out of this interface so a read migration
// cannot accidentally bypass the future permission check and audit path.
type WorkspaceReadActions interface {
	WorkspaceCatalogFor(ctx context.Context, sessionID string) (WorkspaceCatalogSnapshot, error)
	WorkspaceGitReposFor(ctx context.Context, sessionID string) (dto.GitReposResult, error)
	GitLogFor(ctx context.Context, sessionID, repo string, limit int) (dto.GitLogResult, error)
	WorkspaceChangesFor(ctx context.Context, sessionID, repo string, limit int) (dto.WorkspaceChangesResult, error)
	WorkspaceDiffFor(ctx context.Context, sessionID, repo string, query dto.WorkspaceDiffQuery) (dto.WorkspaceDiffResult, error)
	WorkspaceCommitDetailFor(ctx context.Context, sessionID, repo, hash string, limit int) (dto.GitCommitDetail, error)
	WorkspaceCommitFileContentFor(ctx context.Context, sessionID, repo, hash, relPath string, limit int64) (dto.FileContent, error)
}

// WorkspaceCatalogSnapshot is the workspace projection needed to render the
// project picker and session grouping. It is read-only and session-scoped only
// for routing to the owning sessiond; the workspace list itself is global.
type WorkspaceCatalogSnapshot struct {
	Workspaces        []protocol.WorkspaceInfo
	SessionWorkspaces map[string]string
	CurrentWorkspace  *protocol.WorkspaceInfo
}

// HistorySearchActions binds the existing HistorySearch port to the
// frontend's current view session. The search semantics are unchanged.
type HistorySearchActions interface {
	SearchHistoryFor(ctx context.Context, sessionID, query string, limit int) (dto.SearchResult, error)
}

// SwitchActions binds the existing switch methods to an explicit session.
// The methods and their semantics are otherwise identical to port.Switches.
type SwitchActions interface {
	SetFullAccessFor(ctx context.Context, sessionID string, on bool) (bool, error)
	SetPermissionProfileFor(ctx context.Context, sessionID, profile string) (string, error)
	SetAllowDesktopFor(ctx context.Context, sessionID string, on bool) (bool, error)
	SetAllowNetFor(ctx context.Context, sessionID string, on bool) (bool, error)
	SwitchEffortFor(ctx context.Context, sessionID, level string) error
	SetReasoningEffortFor(ctx context.Context, sessionID, effort string) error
	SetLoopLimitFor(ctx context.Context, sessionID string, limit int) error
	SetSessionReleaseWindowFor(ctx context.Context, sessionID string, window int) (int, error)
	SessionReleaseWindowFor(ctx context.Context, sessionID string) int
	SwitchPluginFor(ctx context.Context, sessionID, name string) error
	// ReloadPluginsFor 重扫该会话所在 sessiond 的插件根（GUI 刷新键的线上落点）。
	ReloadPluginsFor(ctx context.Context, sessionID string) error
	// ReadPluginDocumentFor 按需读取该会话所在 sessiond 的插件文档（plugin.md / README.md / SKILL.md）。
	ReadPluginDocumentFor(ctx context.Context, sessionID, pluginName, kind, skillName string) (dto.PluginDocument, error)
}
