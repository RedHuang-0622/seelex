package dto

import "time"

// QueueItem is the durable lifecycle queue projection. It intentionally carries
// no internal payload or storage path.
type QueueItem struct {
	Seq       uint64 `json:"seq"`
	ItemID    string `json:"item_id"`
	RequestID string `json:"request_id,omitempty"`
	TurnID    string `json:"turn_id,omitempty"`
	Content   string `json:"content"`
	// ClientMsgIDs 是这条排队输入的提交身份（client_msg_id 幂等键）。落盘与
	// 重灌都必须携带：丢了它，崩溃恢复晋升出的用户行在前端无法被乐观回显认领
	// （收敛起见前端只能退化为一对一正文认领）。旧数据无此字段 = 身份缺失，
	// 读端按现状退化，不造第二判据。
	ClientMsgIDs []string  `json:"client_msg_ids,omitempty"`
	State        string    `json:"state"`
	SendCount    int       `json:"send_count,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// QueueRecoveryReport is the item-level durable queue recovery result.
type QueueRecoveryReport struct {
	SessionID string      `json:"session_id"`
	Resent    []QueueItem `json:"resent,omitempty"`
	Dropped   []QueueItem `json:"dropped,omitempty"`
	Pending   []QueueItem `json:"pending,omitempty"`
}
