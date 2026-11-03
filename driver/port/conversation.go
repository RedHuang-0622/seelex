package port

// conversation.go —— 会话内容面（owner：`application/conversation/*` +
// `application/history`；板侧 unit：conversationunit）。
//
// 五个接口五件事，彼此不可合并（plan §1 第 6/22/23/24/25 行）：
//
//	History              → session.history（翻页窗口的语义在这里）
//	MessageEdit          → session.edit_and_fork（**原子性留 owner**，端口不许拆成两条）
//	Queue                → queue.reorder / queue.recall
//	ConversationSessions → conversation.view / conversation.chat / conversation.recover
//	HistorySearch        → history.search
//
// 形状来源：`gui/dependencies.go` 的同名接口（D2）；`model.*` 换回 `contract/protocol`
// 的真身（`middle/protocol/model` 只是同一性别名包，见它的包注释）。

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// History 是会话历史的翻页读面（唯一 owner：`application/history` 的 Application）。
//
// 翻页只移动可见窗口，数据不动；页大小与"还有没有更早一页"的判据在 owner 里。
// 两条方法都作用在**当前视图会话**上——视图会话是前端本地状态，所以它们的
// 跨进程形态由 `Reads`（`read.go`，显式带 sessionID）承担，不在这里复制一份。
type History interface {
	LoadMoreHistory(ctx context.Context, limit int) error
	LoadLatestHistory(ctx context.Context) error
}

// MessageEdit 是「编辑用户消息并自动分叉」的原子能力面（唯一 owner：
// `application/conversation/edit` 的 EditApplication）。
//
// 它由 owner 一次调用完成分叉 + 提交，端口不得拆成 ForkSession + Submit 两条
// 请求（那会把原子性交给调用方）。
type MessageEdit interface {
	EditUserMessageAndFork(ctx context.Context, parentID string, request protocol.EditUserMessageForkRequest) (protocol.EditUserMessageForkResult, error)
}

// Queue 是排队输入的编辑面（唯一 owner：`application/conversation` 的
// QueueApplication）：只作用于回合运行期间排队的输入，不触碰正在跑的回合。
type Queue interface {
	ReorderQueuedInput(ctx context.Context, sessionID string, from, to int) error
	RecallQueuedInput(ctx context.Context, sessionID string, index int) (string, error)
}

// ConversationSessions 是统一主/子代理会话读写面（唯一 owner：
// `application/conversation.UnifiedApplication`）。
type ConversationSessions interface {
	View(ctx context.Context, ref dto.ConversationSessionRef, request dto.ConversationViewRequest) (dto.SessionRecordPage, error)
	Chat(ctx context.Context, ref dto.ConversationSessionRef, request dto.ConversationChatRequest) (dto.ChatReceipt, error)
	Recover(ctx context.Context, ref dto.ConversationSessionRef) (dto.SessionRecovery, error)
}

// HistorySearch 是压缩栈索引的历史检索面（唯一 owner：
// `application/conversation/search.Application`）。
type HistorySearch interface {
	SearchHistory(ctx context.Context, query string, limit int) (dto.SearchResult, error)
}
