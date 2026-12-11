package model

// queue_commit.go — 就绪队列**整批提交**的载荷与回执（两段队列的第二段入口）。
//
// 两段队列的划法（设计稿 §1.2）：
// 编辑队列在前端（本地事实：可排序、可退回编辑、可删除，全程不打后端），
// 就绪队列在服务端（权威、append-only：只有 commit 入口追加，loop 只读并清空）。
// 这两个结构就是"编辑队列 → 就绪队列"那次整批提交的唯一载荷形状。
//
// ClientMsgID 是**幂等键**：同一条消息重复提交（或与既有就绪队列条目重号）只入队
// 一次，因此它在同一批里必须唯一（唯一性判据在 `contract/hub` 的
// `QueueCommitParams.Validate`）。

// QueueCommitItem 是整批提交里的一条输入。
type QueueCommitItem struct {
	// ClientMsgID 是客户端生成的幂等键（必填；同一批内唯一）。
	ClientMsgID string `json:"client_msg_id"`
	// Content 是这一条的正文（必填非空）。
	Content string `json:"content"`
	// ImageRefs 是图片附件 ref 列表（可选：只传 ref，不传字节；字节留在目标会话的
	// 媒体分区里，由目标宿主按 ref 解析）。
	ImageRefs []string `json:"image_refs,omitempty"`
	// DocumentRefs 是文档附件 ref 列表（可选；口径同 ImageRefs）。
	DocumentRefs []string `json:"document_refs,omitempty"`
}

// QueueCommitReceipt 是整批提交的权威回执。
type QueueCommitReceipt struct {
	// Accepted 表示这次提交被接受（false = 整批被拒，未入队任何一条）。
	Accepted bool `json:"accepted"`
	// SessionID 是这次提交落到的会话（权威就绪队列的归属会话）。
	SessionID string `json:"session_id,omitempty"`
	// Enqueued 是**实际入队**的条数。
	Enqueued int `json:"enqueued"`
	// Skipped 是**被幂等跳过**的条数（client_msg_id 已在就绪队列里）。
	Skipped int `json:"skipped"`
}
