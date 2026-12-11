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
//
// 线上现状（W3 记账，C3；逐格台账在 `driver/hubclient/conversation_faces.go`，
// 机器判据在 `test/driver_conversation_faces_test.go`）：
//
//   - `History`：**数据面已上线**——`session.history`（v2，板侧 `handleSessionHistory`）
//     由 `Reads.History`（显式 sessionID + before_seq）承载；本接口的两条方法作用在
//     "当前视图会话"上，而视图会话是前端本地状态，所以它的跨进程形态只能是 `Reads`。
//     也就是说这一面**没有**独立线上方法，将来也不该为它多造一条。
//   - `MessageEdit` / `Queue` / `ConversationSessions` / `HistorySearch`：`contract/hub`
//     的 `DriverToBoardMethods()` 里没有对应方法，`application/hub/server` 的
//     `methodHandlers` 里也没有任何条目 ⇒ 四组都是**mono 专有声明**，待 W4 按 plan 留的
//     名字接线。本批不新增协议方法、不摆空壳。
//
// 已知边界债（照着接口名搬就会踩的四处，如实记账不粉饰）：
//
//  1. `ConversationSessions` 把**写面与读面焊在一个接口**里：`Chat` 是一次真实用户回合
//     （`dto.ConversationChatRequest{Message, WaitMS}` → `ChatReceipt{JobHandle, TimedOut}`），
//     `View`/`Recover` 是纯读。D7 要求"同一 unit 内关键/边缘混合时必须分别暴露接口"，
//     这里没有落点：读面坏了要硬失败，写面坏了要兜底上报，一个接口只能有一种姿态。
//     W4 接 `conversation.*` 前必须先拆成 reader / chatter。
//  2. `Chat` **没有幂等键**：板侧的 `turn.on` 与 `interaction.answer` 都靠 `client_msg_id`
//     去重（`contract/hub/read.go` 的 `InteractionAnswerParams.ClientMsgID` 注释与 `turn.on`
//     同一取向），而这里请求只有正文与等待时长。跨进程之后驱动重试一次就会真的跑第二回合。
//  3. `Queue` 的两条编辑**按投影下标寻址**（`application/conversation/queue.go` 的
//     `ReorderRequests(from, to)` / `RecallRequest(index)`），回执只有 `error` / 文本；
//     而 owner 内部会 `BumpRevision` + `PublishSnapshot`。过界后驱动"改成功了但不知道新
//     revision"，两个客户端同时编辑时下标还会指向不同条目——上协议前需要条目 id 或版本。
//  4. `HistorySearch` 的签名只说 `limit`，返回的 `dto.SearchResult` 却是 **token 预算**口径
//     （`Budget` / `Truncated` / `Note`），端口里没有一句判据说明 limit 是命中条数还是预算。
//     不先回答这一格，两个客户端就会各按自己的理解传。
//
// `MessageEdit` 的原子性约束在下面接口注释里（不许拆成两条请求），这里不再重复。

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
	// ReorderQueuedInput / RecallQueuedInput 是**已登记的废弃面**（旧编辑端口）：
	// 就绪队列 append-only，排序与撤回属于前端那一段（编辑队列）。
	// 旧面 = queue.reorder / queue.recall；新面 = QueueCommit；调用方 = GUI 与 TUI；
	// 删除里程碑 = M3 前端停用后删除；
	// 归零验证命令 = go test ./driver/... ./gui -count=1。
	ReorderQueuedInput(ctx context.Context, sessionID string, from, to int) error
	RecallQueuedInput(ctx context.Context, sessionID string, index int) (string, error)
	// QueueCommit 整批提交到就绪队列（两段队列的第二段入口）。
	//
	// 形状与协议层逐字一致（protocol.QueueCommitItem 只带附件 ref，附件由目标
	// 宿主按 ref 解析）：条目按入参顺序追加到队尾，同 client_msg_id 幂等跳过。
	QueueCommit(ctx context.Context, sessionID string, items []protocol.QueueCommitItem) (protocol.QueueCommitReceipt, error)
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
