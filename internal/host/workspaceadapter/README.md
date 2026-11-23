# internal/host/workspaceadapter

## 生态位

把 `store/workspace.Repo` 的存储事实投影为 Application/Runtime 使用的工作区 DTO。
调用方是 `internal/host` 的兼容层与 sessiond 组合根。

## 职责

- 工作区摘要、连接配置摘要和文件/git 只读结果的形状转换。
- 将口令写入的字符串语义还原为存储层指针三态。
- 透传 `Refresh`，让 sessiond 在生成跨会话工作区投影前能重新读取 hub 写入的
  `workspace_index.json`；适配器不得把这层可选能力藏在具体 `Repo` 后面。

## 非职责

- 不拥有项目根、连接配置或密文；这些仍在 `store/workspace`。
- 不校验路径 containment、不写文件、不决定 SSH/git 安全边界。

## 兼容与删除

`internal/host.WorkspacePort` 是 `workspaceadapter.Port` 的类型别名，仅保留旧调用点。
所有调用方直接迁到本包后删除该别名。

## 验证

```text
go test ./internal/host/workspaceadapter ./internal/host/... ./boot/sessiondapp/...
go build ./...
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### workspace.go

- `func (port Port) Create(name, rootPath, gitRemote string) (model.WorkspaceInfo, error)`
- `func (port Port) Get(id string) (model.WorkspaceInfo, error)`
- `func (port Port) List() []model.WorkspaceInfo`
- `func (port Port) Delete(id string) error`
- `func (port Port) BindSession(sessionID, workspaceID string) error`
- `func (port Port) UnbindSession(sessionID string) error`
- `func (port Port) SessionWorkspace(sessionID string) (model.WorkspaceInfo, bool)`
- `func (port Port) AllBindings() map[string]string`
- `func (port Port) Refresh() error` — Refresh reloads the shared workspace index before cross-process readers
- `func (port Port) DetectGitRemote(rootPath string) string`
- `func (port Port) ListTree(root, relPath string, depth int) (dto.TreeListing, error)`
- `func (port Port) CountFiles(root string) (dto.TreeCount, error)`
- `func (port Port) GitLog(root string, limit int) (dto.GitLogResult, error)`
- `func (port Port) GitChanges(root string, limit int) (dto.WorkspaceChangesResult, error)`
- `func (port Port) GitCommitDetail(root, hash string, limit int) (dto.GitCommitDetail, error)`
- `func (port Port) GitRepos(root string, limit int) (dto.GitReposResult, error)`
- `func (port Port) ReadFile(root, relPath string, limit int64) (dto.FileContent, error)`
- `func (port Port) GitCommitFileContent(root, hash, relPath string, limit int64) (dto.FileContent, error)`
- `func (port Port) WriteFile(root, relPath string, content []byte) (dto.FileWriteResult, error)`
- `func (port Port) adapt(item workspace.Info) model.WorkspaceInfo`
- `func (port Port) WorkspaceConnection(id string) (model.WorkspaceConnection, error)`
- `func (port Port) SetWorkspaceConnection(id string, change model.WorkspaceConnectionChange) (model.WorkspaceConnection, error)`
- `func adaptConnection(conn workspace.Connection) model.WorkspaceConnection`
- `func displayName(rootPath, fallback string) string`

### workspace_test.go

- `func TestPortRefreshSeesBindingsWrittenByAnotherProcess(t *testing.T)`
