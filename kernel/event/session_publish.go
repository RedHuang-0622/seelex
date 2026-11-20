package event

// session_publish.go —— SessionAwareHub 探测与回退的唯一判据（AGENTS §8）。
//
// Hub 的可选扩展 SessionAwareHub（见 hub.go：装配层天然满足、测试桩只需实现
// Hub）此前在 assembly、execution/subagentview、session/viewstate、
// kernel/context 五个调用点各自 `.(SessionAwareHub)` 断言一回——同一判据的
// 第二份实现。现收敛到本函数：实现了扩展就按会话路由键发布，否则退化为普通
// Publish（SessionID 为空，语义即 SessionAwareHub 注释所述的可选降级）。

// PublishWithSession 按 SessionAwareHub 能力发布事件：有扩展走会话路由键，
// 无扩展回退普通 Publish。
func PublishWithSession(hub Hub, kind EventKind, revision uint64, requestID, sessionID string, payload any) Event {
	if aware, ok := hub.(SessionAwareHub); ok {
		return aware.PublishSession(kind, revision, requestID, sessionID, payload)
	}
	return hub.Publish(kind, revision, requestID, payload)
}
