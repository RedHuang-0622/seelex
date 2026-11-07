# board/foundation

## 生态位

四个领域 Board 共用的 actor 与投影状态底座。调用方是 `todoboard`、`taskboard`、`subagentboard`、`teamworkboard`。

## 职责与边界

负责串行命令处理、按事实键幂等、维护 revision/active_seq/persisted_seq、合并 upsert/remove/reset。不拥有业务事实，不读写磁盘，不访问 hub。

## 文件结构

- `actor.go`：有界 mailbox、Apply/Snapshot、关闭屏障。
- `state.go`：通用行集合和 `BoardChanged` 生成。

## 核心实现

`Actor[T]` 使用 `internal/actor` 的单消费者底座；Close 先关闭新投递，再投递屏障排空此前命令。

## 数据流

领域事实进入 `Apply`，回调返回 `Change`，状态更新后生成带双水位的 `BoardChanged`；读取方通过 `Snapshot` 取不可变副本。

## 依赖方向

允许依赖 `contract/protocol` 与 `internal/actor`。禁止依赖 hub、store、sessiond 或具体领域 Board。

## 并发与错误语义

每个 actor 一个消费者；幂等键重复时返回 `applied=false`；Close 后 Apply 返回 `ErrBoardClosed`。

## 扩展方式

新 Board 复用 `Actor[T]`，只实现 `ApplyFunc` 与事实键；需要跨 Board 组合时放到上层，不修改 actor 增加业务分支。

## Review 指南

重点检查事实键是否稳定、actor 内是否出现 I/O、Close 是否可重复、快照是否深拷贝。

## 测试与验证

`go test ./application/execution/board/foundation -count=1`
