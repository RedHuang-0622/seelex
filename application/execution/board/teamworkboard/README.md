# board/teamworkboard

## 生态位

独立团队看板投影，不复用主会话 WorkTableView。

## 职责与边界

负责 `dto.TeamworkBoardView` 的版本化 payload；不处理主会话 todo/task/subagent 行。

## 文件结构

- `board.go`：视图事实、JSON payload 与 snapshot。
- `board_test.go`：独立 payload 判据。

## 核心实现

复用 foundation actor；视图整体替换，payload 不进入 WorkItem 行。

## 数据流

Teamwork 只读投影 → TeamworkBoard actor → `BoardChanged{board=teamwork}`。

## 依赖方向

依赖 foundation、dto、protocol；禁止依赖 teamwork 写入实现。

## 并发与错误语义

actor 串行；nil 视图表示整块退场；编码失败显式报错。

## 扩展方式

团队视图结构变化只改 `dto.TeamworkBoardView` 和渲染契约。

## Review 指南

确认团队事实没有反向成为主工作台后端聚合。

## 测试与验证

`go test ./application/execution/board/teamworkboard -count=1`
