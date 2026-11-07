# board/todoboard

## 生态位

Todo 领域只读投影，消费 `kind=todo` 的 TaskRecord。

## 职责与边界

负责 todo 行、状态与批次投影；不处理 task、plan、subagent 或 teamwork。

## 文件结构

- `board.go`：事实形状、单行增量与全量 reset。
- `board_test.go`：领域过滤判据。

## 核心实现

复用 `kernel/worktable.TaskRecordToWorkItem`，通过 `foundation.Actor` 串行化。

## 数据流

TaskRecord → TodoBoard actor → `BoardChanged{board=todo}`。

## 依赖方向

依赖 foundation、dto、protocol 和 kernel/worktable；禁止依赖其他 Board 或 store。

## 并发与错误语义

非 todo 事实显式报错；重复事实由幂等键丢弃。

## 扩展方式

todo 状态或排序变化应改 `kernel/worktable` 的共享行投影，再在此处接入。

## Review 指南

确认没有 task/subagent 分支混入，也没有第二份三态映射。

## 测试与验证

`go test ./application/execution/board/todoboard -count=1`
