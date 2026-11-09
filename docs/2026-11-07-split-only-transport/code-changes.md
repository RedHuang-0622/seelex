# 代码变更摘要

## G1a：持久队列身份贯通（已完成，未 commit）

红→绿证据：
- 红：`TestQueueRecoverInputsCarriesDurableClientMsgIDs` 首跑 FAIL——重灌后 `ClientMsgIDs = []`；
- 绿：修复后 `go test ./store/ ./application/conversation/ ./application/assembly/... ./kernel/session/ ./contract/dto/ -count=1` 全 ok；
- 存储面新钉：`TestQueueEnqueuePersistsClientMsgIDsAndRecoverCarriesThem`（落盘→恢复 round-trip）。

| 文件 | 类型 | 说明 |
|------|------|------|
| `contract/dto/queue_item.go` | 契约 | `QueueItem.ClientMsgIDs []string`（omitempty，wire 兼容） |
| `store/session/session.go` | 存储 | `QueueRow.ClientMsgIDs` + `NewQueueRowWithIDs`/`EnqueueWithIDs`（旧签名保留为 nil 转发） |
| `store/lifecycle.go` | 存储 | `queueEnqueue` 携身份落盘；删无调用方 `newQueueItem`（§8） |
| `store/queue_consume.go` | 存储 | `queueEnqueueWorkspace`/`queueItemView` 携身份 |
| `store/runtime_api.go` | 存储 | `Router.QueueEnqueueWorkspace` 加 clientMsgIDs 参 |
| `kernel/session/queue_wire.go` | 内核 | `SessionQueuePort.QueueEnqueueWorkspace` + `QueueEnqueueInput` 加参 |
| `internal/host/sessionadapter/session_port.go` | 宿主 | 端口实现透传 |
| `application/conversation/queue.go` | 应用 | `DurableEnqueue` 加参；`RecoverInputs` 用 `WithClientMsgIDs` 挂回身份（旧数据空切片=no-op 退化） |
| `application/assembly/service_assembler_applications.go` | 装配 | 接线透传 |
| 测试 5 文件 | 测试 | 红测 2 条 + 机械签名更新（nil） |

偏差记录：`host_turn.go Request.ClientMsgIDs` 从 G1a 移入 G1b（其身份源在提交路径 hub turn.on，归并到那里一次贯通）。

范围调整说明（对 plan.md）：G1a 收窄为"持久队列身份"，G1b 扩为"提交链身份"（p4 静态 id + startTurn 透传 + host_turn.Request）。
