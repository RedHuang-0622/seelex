# store/task

## 生态位

会话级 `TaskRecord` 聚合快照的持久化 owner。消费方是 session runtime 的
任务落盘/冷恢复适配器；Board 只消费恢复后的任务事实，不反向拥有状态。

## 职责与非职责

- 职责：按 project/session 作用域追加完整 `dto.TaskStateSnapshot`，读取最后一条完整快照。
- 非职责：task 状态机、todo 顺序语义、Board 投影、工具执行或前端展示。

## 依赖方向

仅依赖 `contract/dto`、`store/internal/layout`、`store/root` 与标准库；不得
import 根 `store`、Application、Backend、Middle 或 Board 实现。

## 数据布局

`<sessionRoot>/task-state.jsonl`。每行是一次完整聚合快照；残尾和坏行跳过，
最后一条合法快照为当前读数。`revision` 是会话内任务版本，`persisted_seq`
是该快照对应的消息持久水位。

## 写入语义

- `revision` 由应用侧 task-state 端口维护，任务内容变化时单调递增；
  只有 `persisted_seq` 前进时允许保持同一 revision。
- 相同内容、相同水位重复提交是幂等空操作。
- 底层写入失败时不推进内存 revision/persisted 水位，调用方必须显式收到错误。
- 冷恢复优先加载本通道；只有通道缺失时才回退旧 `SessionRecord.Tasks`。
- Board 只消费恢复后的 TaskRecord，不反向写入本文件。

## 并发与错误

写入使用会话/模块锁并 `Sync`；同一会话串行追加，不同会话互不阻塞。缺失文件
是正常空状态，读取 I/O 错误显式上抛。

## 测试

```text
go test ./store/task -count=1
go test ./boot/sessiondapp -run 'TaskState|TaskRecovery' -count=1
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### store.go

- `func New(layout *storelayout.Layout) *Store` — New constructs the task-state store.
- `func (store *Store) Save(_ context.Context, key dto.SessionKey, snapshot dto.TaskStateSnapshot) error` — Save appends one complete task aggregate snapshot.
- `func (store *Store) Load(_ context.Context, key dto.SessionKey) (dto.TaskStateSnapshot, bool, error)` — Load returns the latest complete snapshot. A missing channel is a normal
- `func (store *Store) path(key dto.SessionKey) string`
- `func scopeOf(key dto.SessionKey) storelayout.Scope`

### store_test.go

- `func TestTaskStateLastSnapshotWinsAcrossMissingAndCorruptTail(t *testing.T)`
- `func TestTaskStateScopesByProjectAndSession(t *testing.T)`
