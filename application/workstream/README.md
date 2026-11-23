# application/workstream

## 生态位

`application/workstream` 是 Goal 聚合与统一 Subagent 派发的共享应用层用例包，实现零依赖契约端口 `contract.DispatchPort`。主要调用方为工具层（经 `contract.DispatchPort`）、`application/assembly` 以及组合根 `boot/sessiondapp`。

## 职责与非职责

- **职责**：维护单次/批量 Subagent 派发的批次取消组（`CancelBatch`）、并发度信号量（`MaxConcurrency`）与按会话维度的在飞计数（`InFlightCount`，供 M3 `goal_done` 门禁读取）。
- **非职责**：不直接操作子进程、git worktree 或底层存储；不 import `backend/...`、`store/...` 或 `boot/...`。

## 目录结构

- `dispatcher.go`：`Dispatcher`、`Executor`、`JobLedger` 与 `contract.DispatchPort` 实现。
- `dispatcher_test.go`：并发限流、批次取消与在飞计数回落单测。

## 核心实现

- `Dispatcher` 实现 `contract.DispatchPort`，通过窄端口 `Executor` 与 `JobLedger` 完成派发与终态写回。
- `CancelBatch` 按 `batchID` 触发批次共享 `context.CancelFunc`，使批次内所有子代理统一收敛。

## 依赖方向

仅允许依赖标准库、`contract` 与 `contract/dto`；禁止 import `backend/...`、`store/...`、`boot/...`。具体实现由 `internal/host/workstream_ports.go` 在组合根装配。

## 并发与错误语义

- 批次映射与在飞计数由独立互斥锁保护，不在锁内调用 `Executor.ExecuteSubagent`。
- 批次登记中途失败时，已登记句柄立即合成 `AsyncStateFailed` 终态，不留孤儿 `running` 行。

## Review 指南

- 确认 `application/workstream` 未反向 import `backend`。
- 确认 `CancelBatch` 后 `InFlightCount` 必回落为 0。

## 测试与验证

```text
go test ./application/workstream/... -count=1
```

## 文件与函数索引

- `dispatcher.go`
  - `NewDispatcher(executor Executor, ledger JobLedger) *Dispatcher` — 构造派发器。
  - `(*Dispatcher).InFlightCount(sessionID string) int` — 返回会话当前在飞子代理数。
  - `(*Dispatcher).Dispatch(ctx context.Context, req dto.SubagentDispatchRequest) (dto.SubagentDispatchReceipt, error)` — 批量/单条派发子代理并返回受理回执。
  - `(*Dispatcher).CancelBatch(ctx context.Context, batchID string) error` — 取消整批子代理。
