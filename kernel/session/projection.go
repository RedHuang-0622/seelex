package session_runtime

// projection.go —— 兼容转发层（单一实现已下沉到 contract/protocol）。
//
// 2026-12-11 GUI 闭包收口（docs/2026-11-10-gui-slimming/plan.md M4）：投影只依赖
// 契约类型（TranscriptEvent/Message/dto.ToolEventStatus），唯一实现移到
// `contract/protocol.ProjectConversationEvents`，让 GUI 不必为一次纯投影把整个
// 会话运行时（kernel/session → seelectx/store/kernel）编译进前端闭包。
//
// 本文件只保留同身份别名与一层转发，不复制任何判据。删除条件：本包内
// archive.go / fork.go 及仓库内其余调用方全部改为直接消费
// `protocol.ProjectConversationEvents` 后，删除本文件并收缩引用。

import protocol "github.com/RedHuang-0622/seelex/contract/protocol"

// ConversationProjectionPolicy 是契约投影策略的同身份别名。
type ConversationProjectionPolicy = protocol.ConversationProjectionPolicy

// ProjectConversationEvents 转发到唯一实现 contract/protocol.ProjectConversationEvents。
func ProjectConversationEvents(events []protocol.TranscriptEvent, policy ConversationProjectionPolicy) []protocol.Message {
	return protocol.ProjectConversationEvents(events, policy)
}
