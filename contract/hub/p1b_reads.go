package hub

import (
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// AccountRouteParams identifies the sessiond that owns the runtime account
// projection. The route is required even though the account pool is process
// scoped: the board must not guess an arbitrary host.
type AccountRouteParams struct {
	SessionID string `json:"session_id"`
}

func (p AccountRouteParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: account route requires session_id")
	}
	return nil
}

// AccountRefParams identifies one non-secret account operation.
type AccountRefParams struct {
	SessionID string `json:"session_id"`
	Name      string `json:"name"`
}

func (p AccountRefParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" || strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("hub: account operation requires session_id and name")
	}
	return nil
}

// AccountListResult is the non-secret account projection. APIKeySet reports
// credential presence; the credential value can never be represented here.
type AccountListResult struct {
	Accounts []protocol.AccountInfo `json:"accounts"`
}

// AccountSelectResult acknowledges the account selected by the host owner.
type AccountSelectResult struct {
	Name            string `json:"name"`
	Selected        bool   `json:"selected"`
	SettingsVersion uint64 `json:"settings_version,omitempty"`
	SettingsError   string `json:"settings_error,omitempty"`
}

// Workspace read operation identities.
const (
	WorkspaceReadOpEnvs    = "envs"
	WorkspaceReadOpTree    = "tree"
	WorkspaceReadOpFile    = "file"
	WorkspaceReadOpDiff    = "diff"
	WorkspaceReadOpGitLog  = "git_log"
	WorkspaceReadOpRepos   = "repos"
	WorkspaceReadOpChanges = "changes"
	WorkspaceReadOpCommit  = "commit"
	WorkspaceReadOpCatalog = "catalog"
)

// WorkspaceReadParams is the grouped read-only workspace request. SessionID
// selects the owning sessiond; ProjectID is used by the project-scoped
// environment query.
type WorkspaceReadParams struct {
	SessionID string                 `json:"session_id"`
	Op        string                 `json:"op"`
	ProjectID string                 `json:"project_id,omitempty"`
	RelPath   string                 `json:"rel_path,omitempty"`
	Depth     int                    `json:"depth,omitempty"`
	Repo      string                 `json:"repo,omitempty"`
	Hash      string                 `json:"hash,omitempty"`
	Limit     int64                  `json:"limit,omitempty"`
	Diff      dto.WorkspaceDiffQuery `json:"diff,omitempty"`
}

func (p WorkspaceReadParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: workspace.read requires session_id")
	}
	switch strings.TrimSpace(p.Op) {
	case WorkspaceReadOpEnvs, WorkspaceReadOpTree,
		WorkspaceReadOpFile, WorkspaceReadOpDiff, WorkspaceReadOpGitLog,
		WorkspaceReadOpRepos, WorkspaceReadOpChanges, WorkspaceReadOpCommit,
		WorkspaceReadOpCatalog:
		return nil
	default:
		return fmt.Errorf("hub: unknown workspace.read op %q", p.Op)
	}
}

// WorkspaceReadResult carries exactly the value selected by the operation.
type WorkspaceReadResult struct {
	Environments       []protocol.WorkspaceEnvironmentInfo `json:"environments,omitempty"`
	DefaultEnvironment string                              `json:"default_environment,omitempty"`
	Tree               *dto.TreeListing                    `json:"tree,omitempty"`
	File               *dto.FileContent                    `json:"file,omitempty"`
	Diff               *dto.WorkspaceDiffResult            `json:"diff,omitempty"`
	GitLog             *dto.GitLogResult                   `json:"git_log,omitempty"`
	Repos              *dto.GitReposResult                 `json:"repos,omitempty"`
	Changes            *dto.WorkspaceChangesResult         `json:"changes,omitempty"`
	Commit             *dto.GitCommitDetail                `json:"commit,omitempty"`
	Workspaces         []protocol.WorkspaceInfo            `json:"workspaces,omitempty"`
	SessionWorkspaces  map[string]string                   `json:"session_workspaces,omitempty"`
	CurrentWorkspace   *protocol.WorkspaceInfo             `json:"current_workspace,omitempty"`
}
