# board/subagentboard

## 生态位

Subagent 领域投影，供工作台行和子代理树详情共用。

## 职责与边界

负责 subagent 行、树 payload 与生命周期展示；不拥有 teammate 工作项和团队审计。

## 文件结构

- `board.go`：树 payload 与 subagent TaskRecord 过滤。
- `board_test.go`：树/行分离判据。

## 核心实现

行复用共享 worktable 投影；树编码为 `BoardChanged.Payload`。

## 数据流

子代理树与 task 快照 → SubagentBoard actor → `board.changed`。

## 依赖方向

依赖 foundation、dto、protocol、kernel/worktable；禁止读取 MCP/Tool execution owner。

## 并发与错误语义

actor 内无 I/O；树编码失败显式返回错误。

## 扩展方式

新增树字段先扩展 `dto.SubAgentTreeNode` 与前端 reducer。

## Review 指南

确认没有把 teammate 当 subagent，且树缺失与空树语义不混淆。

## 测试与验证

`go test ./application/execution/board/subagentboard -count=1`
