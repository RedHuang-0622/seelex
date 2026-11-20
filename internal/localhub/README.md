# internal/localhub

## 生态位

`internal/localhub` 是本机 hub 的**零业务事实包**：发现文件（hub.endpoint.json）
的读写与校验、状态目录约定、install id 派生、单实例锁、endpoint 陈旧探针。
调用方：`boot/hubapp`（hub server 自己）与 `boot/supervisorapp`（编排面）——
后者需要同一套发现/锁事实，但不得为此链接 hub server 实现（M2 决策，
docs/2026-11-10-gui-slimming/plan.md）。

## 职责与非职责

职责：endpoint 形状与校验、原子发布/读取/删除、`DefaultHubStateDir` 平台约定、
`DeriveInstallID`、单实例锁（Windows 命名互斥体 / unix flock）、
`CurrentBootID` 与 PID 复用探针。

非职责：不起 hub 进程、不懂 hub 协议与业务命令、不持有会话/会话存储状态、
不做端口传输（那在 `internal/hubwire`）。

## 核心实现

- `HubEndpoint` 六字段冻结（install_id 不入文件：由 stateDir 派生，两处同源）。
- `WriteHubEndpoint` 原子发布（临时文件 → fsync → rename）；`ReadHubEndpoint`
  读并校验；`Status`/`StatusWith` 按 boot_id → pid 存活 → 进程启动时间三段判定
  陈旧（顺序即失败优先级，详见 endpoint.go 注释）。
- `AcquireInstanceLock`：Windows 命名互斥体 / unix flock；被强杀时内核回收句柄
  即释放，不留假占用。

## 依赖方向

允许：Go 标准库、`contract/hub`（协议版本校验）、`internal/fsretry`、
`internal/hubwire`（InstallID）、`store/root`（判活 `ProcessAlive`；机制基座，
闭包纯标准库，2026-11-18 原 `internal/proclive` 下沉至此）。
禁止：`store` 的业务实现面（Router/领域包）、boot/*、driver/*。

## Review 指南

- endpoint 字段集是否仍是六个（加字段必须先修订实施规格 §3）。
- 判定顺序（boot_id → pid → started_at）是否保持——顺序即语义。
- 是否有人把 hub server 的业务状态塞进本包。

## 测试与验证

```text
go test ./internal/localhub ./boot -run "TestHub|TestInstance|TestEndpoint" -count=1
```

## 文件与函数索引

### endpoint.go

- `func HubEndpointPath(stateDir string) string` — HubEndpointPath 返回发现文件路径。
- `func WriteHubEndpoint(stateDir string, endpoint HubEndpoint) error` — WriteHubEndpoint 原子发布发现文件。
- `func ReadHubEndpoint(stateDir string) (HubEndpoint, error)` — ReadHubEndpoint 读发现文件并校验形状。
- `func RemoveHubEndpoint(stateDir string) error` — RemoveHubEndpoint 删除发现文件。
- `func DefaultHubStateDir() string` — DefaultHubStateDir 返回本机的 hub 状态目录。
- `func DeriveInstallID(stateDir string) string` — DeriveInstallID 由 stateDir 派生安装标识。
- `func (e HubEndpoint) Status(now time.Time) EndpointStatus` — Status 用真实探针判定这份 endpoint 是否指向一个活着的 hub。

### lock.go + lock_windows.go / lock_unix.go

- `func AcquireInstanceLock(stateDir, installID string) (*InstanceLock, error)` — AcquireInstanceLock 获取单实例锁。

### probe_windows.go / probe_unix.go

- `func CurrentBootID() string` — CurrentBootID 读内核给出的启动标识。
