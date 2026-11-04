package monoapp

// mono_workspace_adapter.go —— W1 第二批（workspaceunit）的形状适配器（D20）。
//
// 同一姿势、同一纪律：**每个方法一行转发、零判据**，受
// `test/mono_adapter_shape_test.go` 的 AST 门禁管辖。
//
// 本批 17 格：`WorkspaceCatalog` 11 格 + `WorkspaceActions` 6 格
// （`UnbindWorkspace` 自 D23 起带 `ctx`，**有** error：它写视图投影，D21）。
//
// 注意 owner 是两个：读面在 `application/workspace.Application`，写面在
// `application/workspace/switch.UseCase`——所以这里有两个适配器类型，不是一个。

import (
	"context"

	workspace "github.com/RedHuang-0622/seelex/application/workspace"
	workspaceswitch "github.com/RedHuang-0622/seelex/application/workspace/switch"
	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// monoWorkspaceCatalog 折 `port.WorkspaceCatalog`。
type monoWorkspaceCatalog struct {
	owner *workspace.Application
}

var _ port.WorkspaceCatalog = monoWorkspaceCatalog{}

func (adapter monoWorkspaceCatalog) WorkspaceEnvironments(_ context.Context, projectID string) ([]protocol.WorkspaceEnvironmentInfo, string, error) {
	return adapter.owner.WorkspaceEnvironments(projectID)
}

func (adapter monoWorkspaceCatalog) SetWorkspaceEnvironment(_ context.Context, projectID, name string, change protocol.WorkspaceEnvironmentChange) (protocol.WorkspaceEnvironmentInfo, error) {
	return adapter.owner.SetWorkspaceEnvironment(projectID, name, change)
}

func (adapter monoWorkspaceCatalog) DeleteWorkspaceEnvironment(_ context.Context, projectID, name string) error {
	return adapter.owner.DeleteWorkspaceEnvironment(projectID, name)
}

func (adapter monoWorkspaceCatalog) SetDefaultWorkspaceEnvironment(_ context.Context, projectID, name string) error {
	return adapter.owner.SetDefaultWorkspaceEnvironment(projectID, name)
}

func (adapter monoWorkspaceCatalog) WorkspaceGitRepos(_ context.Context) (dto.GitReposResult, error) {
	return adapter.owner.WorkspaceGitRepos()
}

func (adapter monoWorkspaceCatalog) GitLog(_ context.Context, repo string, limit int) (dto.GitLogResult, error) {
	return adapter.owner.GitLog(repo, limit)
}

func (adapter monoWorkspaceCatalog) Changes(_ context.Context, repo string, limit int) (dto.WorkspaceChangesResult, error) {
	return adapter.owner.Changes(repo, limit)
}

func (adapter monoWorkspaceCatalog) Diff(_ context.Context, repo string, query dto.WorkspaceDiffQuery) (dto.WorkspaceDiffResult, error) {
	return adapter.owner.Diff(repo, query)
}

func (adapter monoWorkspaceCatalog) CommitDetail(_ context.Context, repo, hash string, limit int) (dto.GitCommitDetail, error) {
	return adapter.owner.CommitDetail(repo, hash, limit)
}

func (adapter monoWorkspaceCatalog) CommitFileContent(_ context.Context, repo, hash, relPath string, limit int64) (dto.FileContent, error) {
	return adapter.owner.CommitFileContent(repo, hash, relPath, limit)
}

func (adapter monoWorkspaceCatalog) CreateWorkspaces(_ context.Context, requests []dto.WorkspaceCreateRequest) (dto.WorkspaceCreateBatchResult, error) {
	return adapter.owner.CreateWorkspaces(requests)
}

// monoWorkspaceActions 折 `port.WorkspaceActions`。
type monoWorkspaceActions struct {
	owner *workspaceswitch.UseCase
}

var _ port.WorkspaceActions = monoWorkspaceActions{}

func (adapter monoWorkspaceActions) CreateWorkspace(_ context.Context, name, rootPath, gitRemote string) error {
	return adapter.owner.CreateWorkspace(name, rootPath, gitRemote)
}

func (adapter monoWorkspaceActions) BindWorkspace(_ context.Context, workspaceID string) error {
	return adapter.owner.BindWorkspace(workspaceID)
}

// UnbindWorkspace 是零判据转发：**owner 自己**返回 error（它写视图投影，D21），
// 适配器不合成分支、不翻译错误。
func (adapter monoWorkspaceActions) UnbindWorkspace(_ context.Context) error {
	return adapter.owner.UnbindWorkspace()
}

func (adapter monoWorkspaceActions) Tree(_ context.Context, relPath string, depth int) (dto.TreeListing, error) {
	return adapter.owner.Tree(relPath, depth)
}

func (adapter monoWorkspaceActions) FileCount(_ context.Context) (dto.TreeCount, error) {
	return adapter.owner.FileCount()
}

func (adapter monoWorkspaceActions) FileContent(_ context.Context, relPath string, limit int64) (dto.FileContent, error) {
	return adapter.owner.FileContent(relPath, limit)
}

func (adapter monoWorkspaceActions) WriteFile(_ context.Context, relPath, content string) (dto.FileWriteResult, error) {
	return adapter.owner.WriteFile(relPath, content)
}
