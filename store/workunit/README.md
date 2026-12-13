# store/workunit

## 生态位

节点 worktree 现场恢复所需的最小记录形状（`Record`、`WorktreeRecord`、`SchemaVersion`）。
主要调用方：`backend/tool/worktree`（`WorktreeManager.Restore`）。

> **B10e 变更（2026-12-13）**：原先本包持有的旧执行面 `subagents/` 单元记录存储与写链
> （`Store`、`SessionStore`、`Writer`、`SubsessionStamp`、`UnitRecord`、`ErrNotFound`）
> 已随 B10e 下线删除；本包仅保留被 `backend/tool/worktree` 复用的最小 worktree 恢复投影。
> 参见 [`docs/2026-12-12-child-session-management/plan.md`](../../docs/2026-12-12-child-session-management/plan.md) §4.11 B10e。

## 职责与非职责

- 职责：定义 `WorktreeRecord`（`Path`、`Branch`、`MainBranch`、`BaseCommit`）、
  `Record`（`SchemaVersion`、`NodeID`、`Worktree`）与 `SchemaVersion = 1`。
- 非职责：单元记录文件存储（`subagents/` 已下线）、子代理执行、作业调度、
  主会话消息提交、worktree merge 或跨域收口。

## 依赖方向

仅依赖 Go 标准库；禁止 import 根 `store`、Application、Middle、Backend 或其它
store 领域实现。

## 数据兼容

`SchemaVersion = 1` 与既有 JSON tag（`schema_version` / `node_id` / `worktree`、
`path` / `branch` / `main_branch` / `base_commit`）保持不变，向后兼容既有的 worktree
恢复快照。

## 文件与函数

- `record.go`：`SchemaVersion`、`WorktreeRecord`、`Record`。
- `record_test.go`：`TestRecordWorktreeRoundTrip`（JSON 往返用例）。

## 测试

```text
go test ./store/workunit -count=1
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### record_test.go

- `func TestRecordWorktreeRoundTrip(t *testing.T)`
