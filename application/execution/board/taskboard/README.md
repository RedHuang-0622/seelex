# board/taskboard

## 生态位

Task/Plan/Async 领域只读投影，服务于工作台任务视图。

## 职责与边界

负责 plan、task 和后台执行行；排除 todo 与 subagent 行，不持有业务 task 状态。

## 文件结构

- `board.go`：事实形状、领域过滤和 Plan 依赖合并。
- `board_test.go`：跨域排除判据。

## 核心实现

复用 `worktable.TaskRecordToWorkItem`、`PlanNodeTrace`、`PlanDependencies` 与 `AsyncWorkItems`。

## 数据流

运行时 task/plan/async 快照 → TaskBoard actor → `BoardChanged{board=task}`。

## 依赖方向

依赖 foundation、dto、protocol、kernel/worktable；禁止依赖 todo/subagent owner。

## 并发与错误语义

actor 串行处理；相同来源指纹不重复发布。

## 扩展方式

新增 task 行字段必须扩展共享 worktable 投影和 wire 测试。

## Review 指南

检查 plan 依赖是否来自邻接面、异步行是否仍是有界只读投影。

## 测试与验证

`go test ./application/execution/board/taskboard -count=1`
