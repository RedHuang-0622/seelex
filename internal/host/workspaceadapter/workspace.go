// Package workspaceadapter projects the workspace owner into the narrow
// application and runtime ports consumed by the host composition root.
package workspaceadapter

import (
	"path/filepath"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/middle/protocol/model"
	"github.com/RedHuang-0622/seelex/store/workspace"
)

// Port owns only workspace shape conversion. Repository validation, path
// containment, secret storage and file I/O remain in store/workspace.
type Port struct{ Repo *workspace.Repo }

func (port Port) Create(name, rootPath, gitRemote string) (model.WorkspaceInfo, error) {
	w, err := port.Repo.Create(name, rootPath, gitRemote)
	if err != nil {
		return model.WorkspaceInfo{}, err
	}
	return port.adapt(w), nil
}

func (port Port) Get(id string) (model.WorkspaceInfo, error) {
	w, err := port.Repo.Get(id)
	if err != nil {
		return model.WorkspaceInfo{}, err
	}
	return port.adapt(w), nil
}

func (port Port) List() []model.WorkspaceInfo {
	list := port.Repo.List()
	out := make([]model.WorkspaceInfo, len(list))
	for i, w := range list {
		out[i] = port.adapt(w)
	}
	return out
}

func (port Port) Delete(id string) error { return port.Repo.Delete(id) }

func (port Port) BindSession(sessionID, workspaceID string) error {
	return port.Repo.BindSession(sessionID, workspaceID)
}

func (port Port) UnbindSession(sessionID string) error {
	return port.Repo.UnbindSession(sessionID)
}

func (port Port) SessionWorkspace(sessionID string) (model.WorkspaceInfo, bool) {
	w, ok := port.Repo.SessionWorkspace(sessionID)
	if !ok {
		return model.WorkspaceInfo{}, false
	}
	return port.adapt(w), true
}

func (port Port) AllBindings() map[string]string {
	return port.Repo.AllBindings()
}

// Refresh reloads the shared workspace index before cross-process readers
// project bindings. The application-facing port must expose this optional
// capability itself; otherwise the concrete Repo method is hidden behind the
// adapter and a fork binding written by the hub remains "unassociated" in the
// parent sessiond until restart.
func (port Port) Refresh() error {
	if port.Repo == nil {
		return nil
	}
	return port.Repo.Refresh()
}

func (port Port) DetectGitRemote(rootPath string) string {
	return workspace.DetectGitRemote(rootPath)
}

func (port Port) ListTree(root, relPath string, depth int) (dto.TreeListing, error) {
	return port.Repo.ListTree(root, relPath, depth)
}

func (port Port) CountFiles(root string) (dto.TreeCount, error) {
	return port.Repo.CountFiles(root)
}

func (port Port) GitLog(root string, limit int) (dto.GitLogResult, error) {
	return port.Repo.GitLog(root, limit)
}

func (port Port) GitChanges(root string, limit int) (dto.WorkspaceChangesResult, error) {
	return port.Repo.GitChanges(root, limit)
}

func (port Port) GitCommitDetail(root, hash string, limit int) (dto.GitCommitDetail, error) {
	return port.Repo.GitCommitDetail(root, hash, limit)
}

func (port Port) GitRepos(root string, limit int) (dto.GitReposResult, error) {
	return port.Repo.GitRepos(root, limit)
}

func (port Port) ReadFile(root, relPath string, limit int64) (dto.FileContent, error) {
	return port.Repo.ReadFile(root, relPath, limit)
}

func (port Port) GitCommitFileContent(root, hash, relPath string, limit int64) (dto.FileContent, error) {
	return port.Repo.GitCommitFileContent(root, hash, relPath, limit)
}

func (port Port) WriteFile(root, relPath string, content []byte) (dto.FileWriteResult, error) {
	return port.Repo.WriteFile(root, relPath, content)
}

func (port Port) adapt(item workspace.Info) model.WorkspaceInfo {
	out := model.WorkspaceInfo{
		ID:        item.ID,
		Name:      displayName(item.RootPath, item.Name),
		RootPath:  item.RootPath,
		GitRemote: item.GitRemote,
	}
	if item.SSH != nil {
		out.SSH = &model.WorkspaceSSHInfo{
			Host: item.SSH.Host, Port: item.SSH.Port, User: item.SSH.User,
			RemoteRoot: item.SSH.RemoteRoot,
		}
	}
	if item.Git != nil {
		out.Git = &model.WorkspaceGitInfo{Username: item.Git.Username, Kind: item.Git.Kind}
	}
	if conn, err := port.Repo.Connection(item.ID); err == nil {
		out.SSHPasswordSet = conn.SSHPass
		out.GitPasswordSet = conn.GitPass
	}
	return out
}

func (port Port) WorkspaceConnection(id string) (model.WorkspaceConnection, error) {
	conn, err := port.Repo.Connection(id)
	if err != nil {
		return model.WorkspaceConnection{}, err
	}
	return adaptConnection(conn), nil
}

func (port Port) SetWorkspaceConnection(id string, change model.WorkspaceConnectionChange) (model.WorkspaceConnection, error) {
	update := workspace.ConnectionUpdate{}
	if change.SSH != nil {
		update.SSH = &workspace.SSHEndpoint{
			Host: change.SSH.Host, Port: change.SSH.Port, User: change.SSH.User,
			RemoteRoot: change.SSH.RemoteRoot,
		}
	}
	if change.Git != nil {
		update.Git = &workspace.GitAccess{Username: change.Git.Username, Kind: change.Git.Kind}
	}
	if change.ClearSSHPassword {
		empty := ""
		update.SSHPassword = &empty
	} else if change.SSHPassword != "" {
		password := change.SSHPassword
		update.SSHPassword = &password
	}
	if change.ClearGitPassword {
		empty := ""
		update.GitPassword = &empty
	} else if change.GitPassword != "" {
		password := change.GitPassword
		update.GitPassword = &password
	}
	conn, err := port.Repo.SetConnection(id, update)
	if err != nil {
		return model.WorkspaceConnection{}, err
	}
	return adaptConnection(conn), nil
}

func adaptConnection(conn workspace.Connection) model.WorkspaceConnection {
	out := model.WorkspaceConnection{SSHPasswordSet: conn.SSHPass, GitPasswordSet: conn.GitPass}
	if conn.SSH != nil {
		out.SSH = &model.WorkspaceSSHInfo{
			Host: conn.SSH.Host, Port: conn.SSH.Port, User: conn.SSH.User,
			RemoteRoot: conn.SSH.RemoteRoot,
		}
	}
	if conn.Git != nil {
		out.Git = &model.WorkspaceGitInfo{Username: conn.Git.Username, Kind: conn.Git.Kind}
	}
	return out
}

func displayName(rootPath, fallback string) string {
	cleaned := filepath.Clean(strings.TrimSpace(rootPath))
	name := strings.TrimSpace(filepath.Base(cleaned))
	if name == "" || name == "." || name == string(filepath.Separator) || name == "/" || name == `\` {
		return strings.TrimSpace(fallback)
	}
	return name
}
