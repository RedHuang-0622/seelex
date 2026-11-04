package port

// workspace.go —— 工作区与项目环境面（owner：`application/workspace`；板侧 unit：workspaceunit）。
//
// 两个接口按**读写分界**切，不按"界面上哪一屏"切：读面（`WorkspaceCatalog`）是
// 纯查询，写面（`WorkspaceActions`）会改仓库文件。跨进程之后这条分界就是权限边界
// （plan §1 第 28 行：读面可搬，写面**受限搬**——板侧必须校验权限档 + 审计）。
//
// 聚合方式照 plan §3：`workspace.read{op: envs|tree|file|diff|git_log|repos|changes|commit}`
// 一条、`workspace.write{op: create|bind|write_file}` 一条。18 个方法 ≠ 18 条协议。
//
// 形状来源：`gui/dependencies.go` 的同名接口（D2）。
//
// D23：`UnbindWorkspace` 也带 `ctx` 首参（写面跨进程后要能被取消/超时）；mono
// 形态下这个 `ctx` 由 `boot` 的适配器丢弃并注明理由。

// 已知边界债（W3 如实记账，不粉饰）：完整宽口"按读写分界切"今天**没有完全做到**——
// `WorkspaceCatalog`（读面）里长着 4 个会改东西的方法：`SetWorkspaceEnvironment` /
// `DeleteWorkspaceEnvironment` / `SetDefaultWorkspaceEnvironment` / `CreateWorkspaces`。
// 按 plan §1 的判定它们在**写面**：#28 的 `workspace.write{op:create|bind|write_file}`
// 要求板侧校验权限档 + 审计，而"读面"过界时不做那些。所以这不是"现在坏了"，
// 而是**将来搬的时候会漏闸**：谁照着接口名搬 `WorkspaceCatalog`，就会把三条写操作
// 当成读面带过去，那一路没有权限档、没有审计留痕。
//
// P1 的迁移边界用唯一的只读动作口 `WorkspaceReadActions` 落地；宽口暂留只为
// mono 兼容，不进入 `boot.DriverPorts`。四条 Wails 方法
// （`gui/bridge.go` 的 `CreateWorkspaces` / `SetWorkspaceEnvironment` /
// `DeleteWorkspaceEnvironment` / `SetDefaultWorkspaceEnvironment`）都从
// `deps.WorkspaceCatalog` 取，搬方法就要同批改 `gui/bridge.go`、mono 适配器
// （`boot/mono_workspace_adapter.go`）与 `gui/dependencies.go` 的字段绑定。
// **P4 接 `workspace.write` 前必须把四条写方法从宽口拆出**；P1 已上线的
// `workspace.read` 只经只读动作口，不获得任何写权限。

import (
	"context"
	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// WorkspaceCatalog 是项目环境与工作区查询面（唯一 owner：
// `application/workspace.Application`）。
type WorkspaceCatalog interface {
	WorkspaceEnvironments(ctx context.Context, projectID string) ([]protocol.WorkspaceEnvironmentInfo, string, error)
	SetWorkspaceEnvironment(ctx context.Context, projectID, name string, change protocol.WorkspaceEnvironmentChange) (protocol.WorkspaceEnvironmentInfo, error)
	DeleteWorkspaceEnvironment(ctx context.Context, projectID, name string) error
	SetDefaultWorkspaceEnvironment(ctx context.Context, projectID, name string) error
	WorkspaceGitRepos(ctx context.Context) (dto.GitReposResult, error)
	GitLog(ctx context.Context, repo string, limit int) (dto.GitLogResult, error)
	Changes(ctx context.Context, repo string, limit int) (dto.WorkspaceChangesResult, error)
	// Diff 按路径拉只读 unified diff（证据面；元数据面 Changes 永远不带补丁）。
	Diff(ctx context.Context, repo string, query dto.WorkspaceDiffQuery) (dto.WorkspaceDiffResult, error)
	CommitDetail(ctx context.Context, repo, hash string, limit int) (dto.GitCommitDetail, error)
	CommitFileContent(ctx context.Context, repo, hash, relPath string, limit int64) (dto.FileContent, error)
	CreateWorkspaces(ctx context.Context, requests []dto.WorkspaceCreateRequest) (dto.WorkspaceCreateBatchResult, error)
}

// WorkspaceActions 是工作区绑定、树与文件写面（唯一 owner：
// `application/workspace/switch.UseCase`）。
//
// 写面三条（Create/Bind/WriteFile）跨进程后**必须**带权限档校验与审计留痕：
// 端口只声明形状，判据在板侧 unit（C6：hub 是网关，但"网关"不等于"不做权限判断"
// ——权限判断属于板侧策略面，不属于前端）。
type WorkspaceActions interface {
	CreateWorkspace(ctx context.Context, name, rootPath, gitRemote string) error
	BindWorkspace(ctx context.Context, workspaceID string) error
	// UnbindWorkspace 解绑当前视图会话/草稿的工作区。解绑要写视图投影与运行时根，
	// 失败必须让调用方看见（否则前端继续显示旧工作区），所以带 error（D21）。
	UnbindWorkspace(ctx context.Context) error
	Tree(ctx context.Context, relPath string, depth int) (dto.TreeListing, error)
	FileCount(ctx context.Context) (dto.TreeCount, error)
	FileContent(ctx context.Context, relPath string, limit int64) (dto.FileContent, error)
	WriteFile(ctx context.Context, relPath, content string) (dto.FileWriteResult, error)
}
