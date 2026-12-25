# kernel/memory/consolidate

## 生态位

`kernel/memory/consolidate` 是 Seelex 记忆系统 v2（方案 E+）的核心领域包，承接原 `kernel/dream` 的确定性资产（密钥守门、冷路径摘要裁剪、归并裁决），并实现热缓存前缀重放收敛、3 分钟空闲防抖调度、分区单写者 EDF×$c\mu$ 优先队列（含 AoI 同会话合并与 Little's Law 并发槽）、L2 全局单 FIFO + 32 字节 MinHash 三档判重，以及 Dot 双源管辖收敛与 L2 ∥ Dot 双路异步扇出。

主要调用方：`boot/memorydapp`（独立记忆进程）、`boot/sessiondapp` / `boot/dotsessiondapp`（3 分钟防抖触发与交互心跳）、`boot/hubapp`（管辖权鉴权与队列路由）。

权威设计文档：[`docs/arch/memory-system-v2.md`](../../../docs/arch/memory-system-v2.md)。

## 职责与非职责

**职责：**
- 定义消费者窄端口（`LedgerPort`、`WarmReplayPort`、`JurisdictionChecker`、`UpperRefNotifier`、`SemanticMergerPort`、`PathChecker`、`Clock`）与 `store/memory` 默认适配器。
- 纯 Go 确定性 CRUD 裁决（`ArbitrateCRUDOps`）：密钥硬拦截、Evidence 必填、`observed > inferred` 不可降级、局部歧义修订保留原 `[line_from, line_to]` 与未冲突子句、Stern-Brocot `OrderKey` 插槽分配、ACT-R 容量冷归档与跨层 `refs` 标脏清单。
- 回合后 3 分钟空闲防抖定时器（`IdleScheduler`），支持 `<500ns` 零磁盘 I/O 输入框心跳重置。
- 分区单写者 EDF×$c\mu$ 最大堆 + AoI 合并优先队列（`EDFTaskQueue`、`QueueManager`），含 TTL 超窗降级、Little's Law 全局并发槽与暂停/恢复。
- L2 全局单 FIFO 队列 + 32 字节 MinHash 三档判重（`GlobalFIFOQueue`），零打回活锁。
- Dot 双源管辖收敛（`DotConsolidator`）与 Worker L1 落盘后的 L2 ∥ Dot 双路并行异步扇出（`FanOutAfterWorkerL1`）。

**非职责：**
- 不直接管理 OS 进程生命周期或 IPC 传输（归 `boot/memorydapp` / `boot/hubapp`）。
- 不实现底层账本持久化、2-adic 位图或 OS 文件锁（唯一复用 `store/memory` 与 `store/root`）。
- 不自行推断 Dot 管辖权（唯一通过 `JurisdictionChecker` 由 Hub/`store/dot` 裁决）。

## 目录与文件结构

| 文件 | 职责 |
|---|---|
| `ports.go` | 消费者窄端口定义、`ErrNotInJurisdiction`、`DefaultLedgerAdapter`、`StoreUpperRefNotifier`、`OSPathChecker` |
| `secret_guard.go` | 凭证/私钥/DSN 确定性正则守门（`ContainsSecret`） |
| `extractor.go` | TTL 超窗时的冷路径会话摘要裁剪（`ExtractSessionDigest`、`ComputeWindowHash`） |
| `arbiter.go` | 确定性 CRUD 裁决、局部冲突修订、Stern-Brocot 插槽与 ACT-R 冷归档（`ArbitrateCRUDOps`） |
| `warm_replay.go` | 项目 L1 单次热缓存重放收敛、并半格水位跳过、2-adic 最小冲突集召回与报告落盘（`Consolidator.RunProjectTask`） |
| `idle_scheduler.go` | 3 分钟空闲防抖定时器与 `<500ns` 输入框心跳重置（`IdleScheduler`） |
| `project_queue.go` | EDF×$c\mu$ 最大堆 + AoI 同会话合并 + Little's Law 并发槽分区队列（`EDFTaskQueue`、`QueueManager`） |
| `l2_queue.go` | L2 全局单 FIFO 队列 + 32 字节 MinHash 三档同义判重（`GlobalFIFOQueue`） |
| `dot_consolidator.go` | Dot 双源管辖收敛（`DotConsolidator.RunDotTask`）与 L2 ∥ Dot 双路异步扇出（`FanOutAfterWorkerL1`） |

## 依赖方向

- 允许依赖：`contract/dto`、`contract/hub`、`store/memory`、Go 标准库。
- 禁止反向依赖：`boot/*`、`application/*`、`gui/*`、`store` 根包、`kernel/dream`。

## 并发、安全与错误语义

- **分区单写者**：同 `project:<pid>` 与同 `dot:<dot_id>` 严格单协程串行出队，跨分区并发受 `C_max` 信号量限流。
- **单向隔离**：`DotConsolidator` 严格只写 `memory.ScopeDot`，越权返回 `ErrNotInJurisdiction`（`not_in_jurisdiction`），`managed_worker` 强制忽略任何原始对话快照。
- **零热路径阻塞**：`IdleScheduler.OnComposerActivity` 仅持内存短锁调用 `Timer.Reset`，零磁盘 I/O。

## 测试与验证

```text
gofmt -l kernel/memory/consolidate/
go vet ./kernel/memory/consolidate/...
go test -v ./kernel/memory/consolidate/... -count=1
go test -bench="BenchmarkProjectQueueEDFPop|BenchmarkOnComposerActivity" -benchmem ./kernel/memory/consolidate/...
```
