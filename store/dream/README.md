# store/dream — Dream 巩固状态、排他租约与运行报告存储

## 生态位

`store/dream` 是离线记忆巩固（Dream）的**独立叶子存储包**：负责维护三域（`project` / `global` / `dot`）的水位状态（`state.json`）、跨进程 PID+TTL 排他租约锁（`dream.lock`）以及单次巩固执行报告（`runs/<dream_id>/{run.json, report.md}`）。

主要调用方：`kernel/dream`（通过窄端口消费本包）。本包与 `store/memory` 平级，均只依赖标准库与 `store/root`。

| 作用域 | baseDir | 实际落点 |
|---|---|---|
| `project` | `<项目根>/.seelex` | `<项目根>/.seelex/dream/project/{state.json,dream.lock,runs/<dream_id>/...}` |
| `global` | agent 数据根 | `<数据根>/dream/global/{state.json,dream.lock,runs/<dream_id>/...}` |
| `dot` | `<数据根>/dots/<dot_id>`（由 `DotBaseDir` 构造） | `<数据根>/dots/<dot_id>/dream/{state.json,dream.lock,runs/<dream_id>/...}` |

## 职责与非职责

**做**：
- 按三域隔离保存 `State`（`LastSuccessAt`、`LastWindowHash`、`WatermarkTS`、`ProcessedSessions`）；
- `LoadState` 遵循 [`docs/arch/absent-state-reads.md`](../../docs/arch/absent-state-reads.md) 空值档：文件不存在返回零值 `State` 且不创建目录，JSON 损坏或 IO 异常显式返回错误；
- `SaveStateAtomic` 与 `SaveRunReportAtomic` 统一走 `store/root.WriteAtomic`；
- `TryAcquireLease` 使用 `O_CREATE|O_EXCL` 原子抢锁；锁已存在时校验 `ExpiresAt` 与 PID 存活（委托给 `store/root.ProcessAlive`），仅过期或持有进程已退出时才回收重试；
- `ReleaseLease` 核对磁盘 `RunID` 匹配后才删除锁文件，防止误删他人刚接管的锁。

**不做（刻意）**：
- 不挂接 `store` 根包的 `Router` / `jsonRepository` / `storeEngine`；
- 不解释记忆条目内容、不执行 LLM 调用或门禁策略；
- 不跨作用域合并或修改 `store/memory` 账本。

## 目录与文件结构

| 文件 | 职责 |
|---|---|
| `state.go` | 三域路径解析、`State`/`SessionMark` 结构、`LoadState` 与 `SaveStateAtomic` |
| `lease.go` | `Lease` 排他租约获取、陈旧锁回收与 `RunID` 校验释放 |
| `pid_windows.go` / `pid_unix.go` | 平台进程存活探测适配（统一委托 `store/root.ProcessAlive`） |
| `report.go` | `RunReport` 原子落盘（`run.json` 与人读 `report.md`）及按 ID 读取 |
| `state_test.go` | 缺席读、原子读写 round-trip、三域隔离与报告落盘测试 |
| `lease_test.go` | 16 goroutine 并发抢锁互斥、错误 `RunID` 防误删、死 PID 与过期 TTL 回收测试 |

## 依赖方向

- **允许**：标准库、`github.com/RedHuang-0622/seelex/store/root`。
- **禁止**：`store` 根包、`store/memory`、`contract`、`kernel/`、`backend/`、`application/`、`boot/`。

## 并发、存储与错误语义

- 租约文件 `dream.lock` 通过内核级 `O_CREATE|O_EXCL` 保证单作用域同一时刻至多一个活跃持有者；
- 读文件统一使用 `store/root.ReadSharedFile`，在 Windows 下带 `FILE_SHARE_DELETE`，避免与 `WriteAtomic` 的 `rename` 窗口冲突；
- `LoadRunReport` 属于按 ID 显式查找，缺失返回 `fs.ErrNotExist`（哨兵档）。

## Review 指南

- 三域路径是否严格不碰撞（尤其是 dev 布局下 `project` 与 `global` 共用同一 `.seelex` 目录）；
- `LoadState` 缺失时是否绝不建目录，损坏时是否绝不吞错；
- `pidAlive` 是否保持唯一实现委托给 `store/root.ProcessAlive`，未在包内复制系统调用逻辑；
- `ReleaseLease` 是否在 `RunID` 不匹配时保持静默不删锁。

## 测试与验证

```text
go test ./store/dream/... -count=1 -v
go vet ./store/dream/...
```

## 文件与函数索引

### state.go

- `func NormalizeScope(value string) (string, error)` — 校验并归一 Dream 作用域。
- `func DotBaseDir(dataRoot, dotID string) string` — 返回 Dot 专属基目录：`<dataRoot>/dots/<dotID>`。
- `func Dir(baseDir, scope string) string` — 返回作用域的 Dream 存储目录。
- `func StatePath(baseDir, scope string) string` — 返回作用域状态文件 `state.json` 路径。
- `func LockPath(baseDir, scope string) string` — 返回作用域租约锁文件 `dream.lock` 路径。
- `func RunDir(baseDir, scope, dreamID string) string` — 返回单次 Dream 运行的报告目录 `runs/<dreamID>`。
- `func LoadState(baseDir, scope string) (State, error)` — 读取作用域状态；缺失返回零值 State 且不建目录。
- `func SaveStateAtomic(baseDir, scope string, state State) error` — 原子写入作用域状态文件 `state.json`。

### lease.go

- `func TryAcquireLease(baseDir, scope, runID string, ttl time.Duration) (Lease, bool, error)` — 原子获取作用域的 Dream 排他租约锁，过期或死 PID 时安全回收。
- `func ReleaseLease(lease Lease) error` — 仅当磁盘 `RunID` 匹配时删除锁文件。

### pid_windows.go / pid_unix.go

- `func pidAlive(pid int) bool` — 委托给 `store/root.ProcessAlive` 探测进程存活。

### report.go

- `func SaveRunReportAtomic(baseDir, scope string, report RunReport) (jsonPath string, mdPath string, err error)` — 原子写入 `run.json` 与 `report.md`。
- `func LoadRunReport(baseDir, scope, dreamID string) (RunReport, error)` — 按 DreamID 读取 `run.json`。
