package sessiondapp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/RedHuang-0622/seelex/application/assembly"
	apphub "github.com/RedHuang-0622/seelex/application/hub"
	applicationworkspace "github.com/RedHuang-0622/seelex/application/workspace"
	switchworkspace "github.com/RedHuang-0622/seelex/application/workspace/switch"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// SessionP1BInvocations registers account read/select and workspace read
// owner calls. Account mutation and workspace mutation are deliberately absent:
// they belong to the restricted write batches.
func SessionP1BInvocations(sessionAssembly *SessionAssembly) map[string]InvokeHandler {
	if sessionAssembly == nil || sessionAssembly.Application == nil {
		return nil
	}
	components := assembly.ComponentsFor(sessionAssembly.Application)
	accounts := components.Admin.Account
	projects := components.Workspace.Projects
	workspace := components.Workspace.Switch
	out := make(map[string]InvokeHandler)

	if sessionAssembly.Runtime != nil {
		out[apphub.UnitMethodAccountList] = func(_ context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.AccountRouteParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			if err := params.Validate(); err != nil {
				return nil, err
			}
			accounts := sessionAssembly.Runtime.Accounts()
			projected := make([]accountInfo, 0, len(accounts))
			for _, account := range accounts {
				projected = append(projected, accountInfo{
					Name: account.Name, Provider: account.Provider, Model: account.Model,
					Disabled: account.Disabled, Role: account.Role, APIKeySet: account.APIKeySet,
					Fallback:      account.Fallback,
					ContextWindow: sessionAssembly.Runtime.ContextWindowFor(account.Name),
				})
			}
			return contracthub.AccountListResult{Accounts: projected}, nil
		}
	}
	if accounts != nil {
		out[apphub.UnitMethodAccountSelect] = func(ctx context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.AccountRefParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			if err := params.Validate(); err != nil {
				return nil, err
			}
			if err := accounts.SelectAccount(ctx, params.Name); err != nil {
				return nil, err
			}
			return contracthub.AccountSelectResult{Name: params.Name, Selected: true}, nil
		}
		out[apphub.UnitMethodAccountBalance] = func(ctx context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.AccountRefParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			if err := params.Validate(); err != nil {
				return nil, err
			}
			return accounts.AccountBalance(ctx, params.Name)
		}
	}

	if projects != nil || workspace != nil {
		out[apphub.UnitMethodWorkspaceRead] = func(_ context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.WorkspaceReadParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			if err := params.Validate(); err != nil {
				return nil, err
			}
			return workspaceReadResult(params, projects, workspace)
		}
	}
	return out
}

type accountInfo = protocol.AccountInfo

func workspaceReadResult(
	params contracthub.WorkspaceReadParams,
	projects *applicationworkspace.Application,
	workspace *switchworkspace.UseCase,
) (contracthub.WorkspaceReadResult, error) {
	switch params.Op {
	case contracthub.WorkspaceReadOpEnvs:
		if projects == nil {
			return contracthub.WorkspaceReadResult{}, fmt.Errorf("workspace.read(envs): workspace project owner is unavailable")
		}
		environments, current, err := projects.WorkspaceEnvironments(params.ProjectID)
		if err != nil {
			return contracthub.WorkspaceReadResult{}, err
		}
		return contracthub.WorkspaceReadResult{
			Environments: environments, DefaultEnvironment: current,
		}, nil
	case contracthub.WorkspaceReadOpTree:
		if workspace == nil {
			return contracthub.WorkspaceReadResult{}, fmt.Errorf("workspace.read(tree): workspace switch owner is unavailable")
		}
		tree, err := workspace.Tree(params.RelPath, params.Depth)
		if err != nil {
			return contracthub.WorkspaceReadResult{}, err
		}
		return contracthub.WorkspaceReadResult{Tree: &tree}, nil
	case contracthub.WorkspaceReadOpFile:
		if params.Hash != "" {
			if projects == nil {
				return contracthub.WorkspaceReadResult{}, fmt.Errorf("workspace.read(file): workspace project owner is unavailable")
			}
			file, err := projects.CommitFileContent(params.Repo, params.Hash, params.RelPath, params.Limit)
			if err != nil {
				return contracthub.WorkspaceReadResult{}, err
			}
			return contracthub.WorkspaceReadResult{File: &file}, nil
		}
		return contracthub.WorkspaceReadResult{}, fmt.Errorf("workspace.read(file): commit hash is required")
	case contracthub.WorkspaceReadOpDiff:
		if projects == nil {
			return contracthub.WorkspaceReadResult{}, fmt.Errorf("workspace.read(diff): workspace project owner is unavailable")
		}
		diff, err := projects.Diff(params.Repo, params.Diff)
		if err != nil {
			return contracthub.WorkspaceReadResult{}, err
		}
		return contracthub.WorkspaceReadResult{Diff: &diff}, nil
	case contracthub.WorkspaceReadOpGitLog:
		if projects == nil {
			return contracthub.WorkspaceReadResult{}, fmt.Errorf("workspace.read(git_log): workspace project owner is unavailable")
		}
		log, err := projects.GitLog(params.Repo, int(params.Limit))
		if err != nil {
			return contracthub.WorkspaceReadResult{}, err
		}
		return contracthub.WorkspaceReadResult{GitLog: &log}, nil
	case contracthub.WorkspaceReadOpRepos:
		if projects == nil {
			return contracthub.WorkspaceReadResult{}, fmt.Errorf("workspace.read(repos): workspace project owner is unavailable")
		}
		repos, err := projects.WorkspaceGitRepos()
		if err != nil {
			return contracthub.WorkspaceReadResult{}, err
		}
		return contracthub.WorkspaceReadResult{Repos: &repos}, nil
	case contracthub.WorkspaceReadOpChanges:
		if projects == nil {
			return contracthub.WorkspaceReadResult{}, fmt.Errorf("workspace.read(changes): workspace project owner is unavailable")
		}
		changes, err := projects.Changes(params.Repo, int(params.Limit))
		if err != nil {
			return contracthub.WorkspaceReadResult{}, err
		}
		return contracthub.WorkspaceReadResult{Changes: &changes}, nil
	case contracthub.WorkspaceReadOpCommit:
		if projects == nil {
			return contracthub.WorkspaceReadResult{}, fmt.Errorf("workspace.read(commit): workspace project owner is unavailable")
		}
		commit, err := projects.CommitDetail(params.Repo, params.Hash, int(params.Limit))
		if err != nil {
			return contracthub.WorkspaceReadResult{}, err
		}
		return contracthub.WorkspaceReadResult{Commit: &commit}, nil
	case contracthub.WorkspaceReadOpCatalog:
		if workspace == nil {
			return contracthub.WorkspaceReadResult{}, fmt.Errorf("workspace.read(catalog): workspace switch owner is unavailable")
		}
		projection := workspace.Projection()
		result := contracthub.WorkspaceReadResult{
			Workspaces:        append([]protocol.WorkspaceInfo(nil), projection.Workspaces...),
			SessionWorkspaces: make(map[string]string, len(projection.Bindings)),
		}
		for sessionID, workspaceID := range projection.Bindings {
			result.SessionWorkspaces[sessionID] = workspaceID
		}
		currentID := workspace.CurrentWorkspaceID()
		if currentID != "" {
			result.SessionWorkspaces[params.SessionID] = currentID
			for index := range result.Workspaces {
				if result.Workspaces[index].ID == currentID {
					current := result.Workspaces[index]
					result.CurrentWorkspace = &current
					break
				}
			}
		}
		return result, nil
	default:
		return contracthub.WorkspaceReadResult{}, fmt.Errorf("unknown workspace.read op %q", params.Op)
	}
}
