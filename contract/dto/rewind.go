package dto

// SessionRevision 是一次「会话可回退点」的读数：项目/会话、当前最后一条序号、总行数、
// 水位序号与最后一条消息 ID。
//
// 为什么放在 dto 而不是 store：application 层（`application/hitl/checkpoint`）要拿它当
// **跨层数据**用，而 `application` 不得具体依赖 `store`（见 application 的
// TestApplicationWideConcreteDependencyBudget）。store 侧用类型别名指向这里，
// 装配时 `*store.SessionRewinder` 直接满足应用层声明的端口，不需要中间转换。
type SessionRevision struct {
	ProjectID     string `json:"project_id"`
	SessionID     string `json:"session_id"`
	LastSeq       uint64 `json:"last_seq"`
	TotalRows     uint64 `json:"total_rows"`
	WatermarkSeq  uint64 `json:"watermark_seq"`
	LastMessageID string `json:"last_message_id,omitempty"`
}

// RewindReport 是一次回退实际发生了什么：前后两次读数 + 丢掉的行数 + 丢掉的分片。
type RewindReport struct {
	Before        SessionRevision `json:"before"`
	After         SessionRevision `json:"after"`
	DiscardedRows uint64          `json:"discarded_rows"`
	DroppedShards []string        `json:"dropped_shards,omitempty"`
}
