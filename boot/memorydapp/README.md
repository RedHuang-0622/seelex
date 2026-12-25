## 生态位

`boot/memorydapp` 是独立常驻记忆守护进程（`seelex-memoryd`）的**组合根与服务包**，承接记忆系统 v2（方案 E+，见 [`docs/arch/memory-system-v2.md`](../../docs/arch/memory-system-v2.md) §0.5 / §1.3.3 / §2.2）。主要调用方包括：

- [`infra/memoryd`](../../infra/memoryd/)：薄壳 CLI 入口，仅解析旗标后委托本包 `Run` → `Serve` → `Shutdown`；
- `boot/hubapp`：进程内嵌入或经环回 TCP / Unix socket RPC 客户端（`Client`）与独立 `seelex-memoryd` 进程通信；
- 端到端与回归测试：通过直调方法或真实 `net.Listener` 验证收敛、L2 升格、Dot 扇出、暂停/恢复与回滚。

## 职责与非职责

### 职责

- 装配 `kernel/memory/consolidate` 的核心组件：`QueueManager`（`project:<pid>` / `dot:<dot_id>` 分区单写者 EDF×cμ 优先队列）、`GlobalFIFOQueue`（L2 32B MinHash 去重单 FIFO 队列）、`Consolidator` 与 `DotConsolidator`。
- 暴露两套等价消费面：进程内直调 Go 方法（`Enqueue` / `Status` / `Rollback` / `Pause` / `Resume`）与基于 `contract/hub` JSONL 帧协议的 `net.Listener` RPC 服务面，分发扁平直接。
- 在 `project` 作用域收敛落盘后调用 `consolidate.FanOutAfterWorkerL1`，异步并行扇出至 L2 Global FIFO 队列与受权 `dot:<dot_id>` 队列。
- 管理监听地址解析（环回 TCP 与 `unix://`）、`SIGINT`/`SIGTERM` 信号捕获、连接回收与队列排空关闭。

### 非职责

- 不承载记忆收敛算法、MinHash 判重、CRUD 冲突裁决或密钥守门（全部归属 `kernel/memory/consolidate` 与 `store/memory`）。
- 不自行推断 Dot 管辖权或扫描会话目录（由调用方/Hub 注入 `JurisdictionChecker`）。
- 不直接解析命令行 `os.Args`（薄壳入口在 `infra/memoryd/main.go`）。

## 目录与文件结构

| 文件 | 职责 |
|---|---|
| `wiring.go` | `Options`、`BuildServer`、`executeTask`、`WriteVersion`、`SelfCheck`、`Usage` |
| `server.go` | `Server` 直调方法、`Serve`/`Shutdown` JSONL 帧 RPC 传输面与轻量 `Client` |
| `run.go` | `App` 生命周期封装（`Run` → `Serve` + 信号监听 → `Shutdown`）与 TCP/Unix 监听解析 |
| `server_test.go` | 真实环回 `net.Listener` 端到端测试（L1 → L2 MinHash 去重 → Dot 扇出 → status → pause/resume → rollback → shutdown）与直调校验测试 |

## 核心实现

- `BuildServer(opts Options) (*Server, error)`：校验 `dto.MemoryConsolidationConfig`，装配 `DefaultLedgerAdapter`、`GlobalFIFOQueue`、`StoreUpperRefNotifier`、`Consolidator`、`DotConsolidator` 与 `QueueManager`，绑定 `L2StatsProvider` 和 `DaemonPID`。
- `Server.executeTask`：按 `task.Scope` 分流——`dot` 路由至 `DotConsolidator.RunDotTask`（缺省 `BaseDir` 自动按 `memory.DotBaseDir(dataRoot, dotID)` 补齐）；`project` 路由至 `Consolidator.RunProjectTask` 并在成功后执行 `FanOutAfterWorkerL1`。
- `Server.Serve(ln net.Listener)`：使用 `contract/hub.NewFrameReader` / `NewFrameWriter` 按帧分发 `memory.enqueue`、`memory.status`、`memory.rollback`、`memory.pause`、`memory.resume`，未知方法返回 `UNKNOWN_METHOD`。
- `Server.Shutdown(ctx)`：幂等关闭监听器与活跃连接 → 等待 RPC 协程退出 → `QueueManager.Shutdown(ctx)` → `GlobalFIFOQueue.Drain(ctx)` & `Stop(ctx)`。

## 数据流与生命周期

```text
infra/memoryd 或 hubapp
  └─> Run(opts) ─> BuildServer(opts)
        └─> Serve(net.Listener) / 直调方法
              ├─> memory.enqueue(project) ─> project:<pid> EDF×cμ 队列 ─> Consolidator ─> FanOutAfterWorkerL1
              │                                                                               ├─> L2 Global FIFO (MinHash)
              │                                                                               └─> dot:<dot_id> 优先队列
              ├─> memory.enqueue(dot)     ─> dot:<dot_id> EDF×cμ 队列 ─> DotConsolidator (单向写 dots_memory)
              ├─> memory.status           ─> QueueManager.Status() + 域过滤
              ├─> memory.pause / resume   ─> QueueManager.Pause / Resume
              └─> memory.rollback         ─> store/memory.RollbackConsolidation
  └─> SIGINT/SIGTERM 或 Shutdown(ctx) ─> 关监听 ─> 等连接 ─> 排空分区队列 ─> 排空并停止 L2 FIFO
```

## 依赖方向

- 允许依赖：Go 标准库、`boot/shared`、`contract/dto`、`contract/hub`、`kernel/memory/consolidate`、`store/memory`。
- 禁止反向依赖：`kernel/*`、`store/*`、`contract/*`、`application/*` 均不得 import `boot/memorydapp`。

## 并发、存储与错误语义

- 同分区（`project:<pid>` / `dot:<dot_id>`）单写者串行，跨分区受 `MaxConcurrentSlots` 信号量并发保护；L2 全局记忆单 FIFO 串行写入。
- `Shutdown` 严格按「停接新连 → 回收连接 → 排空分区队列 → 排空 L2 队列」顺序执行，确保在途 L1 产出的 L2 升格不会在关闭时丢失。
- `memory.enqueue` 拒绝直接投递 `global` 作用域（L2 仅由 L1 升格扇出驱动）；参数校验失败返回 `BAD_FRAME`，执行错误返回 `INTERNAL_ERROR`，未知方法返回 `UNKNOWN_METHOD`。

## 扩展方式

- 新增 `memory.*` RPC 方法：先在 `contract/hub/methods.go` 与 `contract/hub/memory.go` 登记契约，再在 `Server` 添加直调方法并在 `Server.dispatchFrame` 增加对应 `case`。
- 接入真实模型重放或 Hub 管辖权校验：通过 `Options.Replayer`、`Options.SemanticMerger`、`Options.Jurisdiction` 注入，不修改队列与传输骨架。

## Review 指南

- `dispatchFrame` 必须保持扁平直调，禁止再套中间转发层。
- `Server` 内禁止声明第二处 `protoVersion`（唯一声明点归属 `contract/hub`，本包通过 `boot/shared.WriteVersion` 复出）。
- `Shutdown` 必须幂等且不泄漏连接协程或 L2 后台协程（`-race` 必绿）。

## 测试与验证

```text
gofmt -l boot/memorydapp/
go vet ./boot/memorydapp/...
go test -race -v ./boot/memorydapp/... -count=1
```

## 文件与函数索引

### `wiring.go`
- `WriteVersion(w io.Writer, version string) error`：打印 `--version` 两行输出（委托 `boot/shared.WriteVersion`）。
- `SelfCheck(opts Options) shared.Health`：返回 `seelex-memoryd` 离线自检读数。
- `Usage(out io.Writer) func()`：返回 CLI 帮助文案写出函数。
- `BuildServer(opts Options) (*Server, error)`：装配分区优先队列、L2 FIFO 队列与项目/Dot 收敛器。
- `(*Server).executeTask(ctx context.Context, task consolidate.ConsolidationTask) (dto.MemoryConsolidationReport, error)`：按作用域执行项目 L1 收敛（含 L2 ∥ Dot 扇出）或 Dot 收敛。

### `server.go`
- `(*Server).Start(ctx context.Context)`：幂等启动 L2 FIFO 后台消费协程。
- `(*Server).Addr() net.Addr`：返回当前监听地址。
- `(*Server).DrainL2(ctx context.Context) error`：等待 L2 FIFO 队列排空。
- `(*Server).Enqueue(ctx context.Context, req hub.MemoryEnqueueRequest) (hub.MemoryEnqueueResponse, error)`：路由并入队异步收敛任务。
- `(*Server).Status(ctx context.Context, req hub.MemoryStatusRequest) (hub.MemoryStatusResponse, error)`：查询队列、暂停域与 L2 去重状态。
- `(*Server).Rollback(ctx context.Context, req hub.MemoryRollbackRequest) (hub.MemoryRollbackResponse, error)`：按 `consolidation_id` 回滚账本并统计恢复/移除数。
- `(*Server).Pause(ctx context.Context, req hub.MemoryPauseRequest) (hub.MemoryPauseResponse, error)`：暂停指定分区队列出队。
- `(*Server).Resume(ctx context.Context, req hub.MemoryPauseRequest) (hub.MemoryPauseResponse, error)`：恢复指定分区队列出队。
- `(*Server).Serve(ln net.Listener) error`：在给定监听器上提供 `contract/hub` JSONL 帧 RPC 服务。
- `(*Server).Shutdown(ctx context.Context) error`：优雅关闭监听、连接、分区队列与 L2 FIFO 队列。
- `Dial(addr string) (*Client, error)`：连接运行中的 `seelex-memoryd` RPC 服务。
- `(*Client).Close() error` / `Enqueue` / `Status` / `Rollback` / `Pause` / `Resume`：轻量 JSONL 帧 RPC 客户端方法。

### `run.go`
- `Run(opts Options) (*App, error)`：校验参数并构造守护进程应用实例。
- `(*App).Server() *Server`：返回底层 `*Server`。
- `(*App).Health() shared.Health`：返回离线自检读数。
- `(*App).Serve() error`：打开监听、安装信号捕获并运行服务循环。
- `(*App).Shutdown(ctx context.Context) error`：优雅关闭应用并清理 Unix socket 文件。
