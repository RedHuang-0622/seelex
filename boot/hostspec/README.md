# boot/hostspec

## 生态位

`boot/hostspec` 是 `boot` 层的零依赖契约叶子包，定义 `sessiond --spec` 启动规格文件（`Spec`（含可选 `worker_plugin`）/ `Site` / `Execution` / `Lease` / `Task` / `DotIdentity`）及其读取校验入口。

主要调用方：`boot/hubapp`（launcher 生成 spec 文件）与 `boot/sessiondapp`（子进程与 Dot master 读取并消费 spec）。

## 职责与非职责

- **负责**：定义 `--spec` JSON 结构体、读取并计算 `sha256:` 内容摘要（`LoadSpec`）、读取外部系统提示词文件（`ReadSystemPromptFile`）以及文件权限校验（`OwnerOnlyProblem` / `OwnerOnlyEnforced`）。
- **不负责**：不生成 spec、不管理进程生命周期、不依赖 `boot/sessiondapp` / `boot/hubapp` / `application` / `backend`。

## 目录结构

- `spec.go`：`Spec` 结构体定义、`LoadSpec`、`ReadSystemPromptFile` 及权限校验辅助函数。

## 核心实现与生命周期

1. 调用方通过 `LoadSpec(path)` 读取 `--spec` 文件，计算原始字节的 `sha256:<hex>` 摘要，并将 JSON 解码为 `Spec`。
2. `sessiond` 在完成装配读取后删除 spec 文件（读完即删），仅将 `spec_hash` 写入首事件用于审计。
3. 非 Windows 平台通过 `OwnerOnlyProblem` 检查文件权限（禁止 group/other 可读可写）。
4. `Spec.WorkerPlugin`（`worker_plugin`）是 Dot 派工 Worker 的生效插件名；旧 spec 缺该字段读为空，由 `sessiond` 按 `default` 解析。

## 依赖方向

仅允许依赖 Go 标准库、`contract/dto` 与 `internal/fsretry`；禁止依赖 `boot/sessiondapp`、`boot/hubapp`、`application` 或 `backend`。

## 扩展方式与 Review 指南

- 新增 spec 字段时使用 `omitempty` JSON tag 以保持向后兼容。
- Review 时确认未引入高层包依赖，且 `LoadSpec` 仍返回真实字节摘要。

## 验证

`go build ./boot/hostspec/...`
`go test ./boot/hostspec -count=1`

## 文件与函数索引

### spec.go

- `type Site struct` — spec 的场地段（`Worktree` 与 `RetainDays`）。
- `type Execution struct` — spec 的执行面段（`Surface`、`SessionID`、`ParentUPID`、`WorkItemID`、`MaxSubsessions`、`ParentWorkspaceID`）。
- `type Lease struct` — spec 的租约段（`UPID`、`Epoch`、`ExpiresAt`）。
- `type Task struct` — spec 的任务与身份装配段。
- `type DotIdentity struct` — Dot master 宿主的身份与绑定段。
- `type Spec struct` — `--spec` 文件的顶层聚合结构（含可选 `WorkerPlugin`）。
- `func LoadSpec(path string) (Spec, string, error)` — 读取并解析 spec 文件，同时返回 `sha256:` 摘要。
- `func ReadSystemPromptFile(path string) (string, error)` — 读取外部系统提示词文件并校验权限。
- `func OwnerOnlyProblem(perm os.FileMode) string` — 检查文件权限是否对 group/other 开放。
- `func OwnerOnlyEnforced() bool` — 报告当前平台是否强制执行 owner-only 权限检查。
