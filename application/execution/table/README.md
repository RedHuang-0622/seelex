# application/execution/table

## 生态位

WorkTable runtime 与会话执行投影的装配层。主要调用方是 `application/assembly`；
它把 Plan、task、async、subagent 与 teamwork 事实同步到各自领域 owner，再由
`application/execution/board/boardset` 产生 `board.changed`。

## 职责与非职责

职责：

- 同步 Plan、子代理生命周期和 task scope；
- 驱动 Todo/Task/Subagent/Teamwork 四个独立 Board actor；
- 合并最新 Board snapshot 到 session runtime 的 `Boards`；
- 维护 async/teamwork/subagent/task 生命周期消费者；
- 在 task 变更和持久水位推进时提交会话级 TaskRecord 聚合；
- 生成有界 `TraceBlock`，并发布 `task.changed` 兼容单行增量。

非职责：

- 不拥有统一后端 WorkTable，也不发布 `worktable.changed`；
- 不构建 WorkItem 行、批次或证据截断；这些属于 `kernel/worktable`；
- 不持久化会话，不 import `application/assembly`，不直接操作 GUI/TUI。

## 文件结构

- `runtime.go`：Board 组合、水位、生命周期和公开 runtime 入口；
- `trace.go`、`projection.go`：TraceBlock 与单行投影；
- `consumer.go`、`continuation.go`、`lifecycle.go`：异步消费者与生命周期；
- `../board/`：四个领域 Board、共享 foundation 和 `boardset`。

## 核心实现

`Runtime` 持有每会话 `boardset.Registry`。来源同步完成后调用
`ApplyTasks`、`ApplySubagents` 或 `ApplyTeamwork`；Registry 返回的
`[]BoardChanged` 由注入的 `PublishBoardChanged` 进入 Application event。

事件 envelope 的 revision 取会话视图 revision；`BoardChanged.Revision` 只表示
单个领域 Board 的本地序号。两者不能混用：前端按会话 revision 丢弃陈旧事件，
把 Board 本地从 1 开始的序号当 envelope revision 会让普通 Todo/Task 更新被误判
为陈旧，只有后续整份快照或 subagent 刷新时才重新显形。

`PersistedSeq` 只来自既有 message/draft 写入返回的水位，Board actor 不自行生成。
同一 content fingerprint 在持久水位前进时仍会发布一次 watermark-only 更新。
`NotePersistedFact` 同时触发 TaskRecord 聚合同步落盘；快照失败作为边界错误返回，
不会被下一帧 live event 清除。直接 task 变更（`PublishTaskChanged`）的异步落盘失败
**不再进入生命周期故障面**：内存台账有效，本回合继续，失败以日志显式降级——把用户
操作面的持久化问题交给 fault-guard repanic 会让一次 `task_add` 直接杀死会话
（2026-11-14 未绑定会话现场）。fatal 只保留给真正破坏状态机的 panic。

## 数据流

```text
task/plan/subagent/teamwork sources
  -> Runtime sync
  -> boardset Registry
  -> Todo/Task/Subagent/Teamwork actor
  -> board.changed
  -> frontend WorkTableView composition
```

## 依赖方向

允许依赖 Board owner、`contract/dto`、`contract/protocol`、`kernel/worktable`、
session viewstate 与 lifecycle 端口。禁止依赖 GUI/TUI、store 或完整 Service。

## 并发与错误语义

Registry 锁只负责创建/查找每会话 Board set；每个 Board actor 独占自己的串行投影。
重启后的 Registry 返回 closed 错误，不会在关闭后重新创建 actor。领域 actor 错误会
上抛到 `HandleLifecycleFault`，不再静默吞掉。

## 扩展方式

新增 Board 先建立独立 owner 包，再加入 boardset；新增来源必须只触发对应 Board。
共享契约只放 `contract/dto` 或 `contract/protocol`。

## Review 指南

- 是否又引入后端统一 WorkTable owner 或 `worktable.changed`；
- `active_seq` 与 `persisted_seq` 是否分别来自 transcript 和持久写入；
- `TaskRecord` 聚合同步是否仍只经注入端口，且失败是否显式上抛；
- Todo/Task/Subagent/Teamwork 是否互相串刷新；
- actor 错误、关闭路径和持久化降级是否显式可见。

## 测试与验证

```text
go test ./application/execution/table ./application/execution/board/... -count=1
go test ./application/assembly/integration -run 'WorkTable|Board' -count=1
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。
