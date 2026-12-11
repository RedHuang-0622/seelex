package dto

// queue_commit.go — 就绪队列**整批提交**的宿主内条目形状（两段队列的第二段）。
//
// 两段队列的划法（设计稿 §1.2）：编辑队列在前端（本地事实：可排序、可退回编辑、
// 可删除，全程不打后端），就绪队列在服务端（权威、append-only：只有 commit 入口
// 追加，loop 只读并清空）。
//
// 为什么协议层与宿主内是**两个形状**：协议层 protocol.QueueCommitItem 是传输
// 形状，附件只带 ref（字节留在目标会话的媒体分区里）；目标宿主按 ref 解析成展示
// 元数据后，条目以本形状交给 owner（就绪队列的应用层用例）。
//
// 解析纪律只有一份（application/conversation.ResolveQueueCommitBatch）：任一条
// ref 解析失败（不在本会话媒体分区）→ **整批失败**，不入队任何一条。半批入队会
// 让用户以为这一批都进去了，剩下那几条凭空消失。

// QueueCommitItem 是整批提交里的一条输入（宿主内形状）。
type QueueCommitItem struct {
	// ClientMsgID 是客户端生成的幂等键（必填；同一批内唯一）。
	// 同一条消息重复提交只入队一次——它是就绪队列的幂等判据。
	ClientMsgID string `json:"client_msg_id"`
	// Content 是这一条的正文（必填非空）。
	Content string `json:"content"`
	// Images 是这一条随行的图片展示元数据（可选；字节仍在会话媒体分区）。
	Images []ComposerImage `json:"images,omitempty"`
	// Documents 是这一条随行的文档展示元数据（可选；口径同 Images）。
	Documents []ComposerDocument `json:"documents,omitempty"`
}
