package session_runtime

import (
	"testing"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// TestProjectConversationEventsCarriesTurnID 是 2026-11-14 QA run3 M2 残留
// （loading 期用户输入瞬态双渲染）根因链的红测：
//
// contract/protocol/message.go 对 Message.TurnID 的设计口径是"前端据此用
// **单一身份源**清理 turn:<turn_id>:user 临时行（M2）"——事件载荷
// （publishStart / turn_publication）都带 turn_id，但**快照投影**漏了这格：
// durable 行不复制 event.TaskID（=回合号），前端 overlay 的权威行识别链
// （身份 → client_msg_ids → 正文兜底）在"无 client_msg_ids 的行 + 快照先行"
// 窗口里认不出本轮行，补出第二条同文临时行。
//
// 判据：durable 投影的用户行必须带 TurnID（=event.TaskID），快照权威行与
// 事件载荷从此同一身份源。旧数据 TaskID 为空时字段缺席（omitempty），前端
// 退回既有链——本测试只钉"有身份必随行"。
func TestProjectConversationEventsCarriesTurnID(t *testing.T) {
	events := []protocol.TranscriptEvent{
		{Seq: 2, TaskID: "chat-1794629782954158000-2", Role: "user", Content: "question"},
	}

	messages := ProjectConversationEvents(events, ConversationProjectionPolicy{})
	if len(messages) != 1 {
		t.Fatalf("messages = %#v, want 1", messages)
	}
	got := messages[0]
	if got.TurnID != "chat-1794629782954158000-2" {
		t.Fatalf("用户行 TurnID = %q, want 回合号（event.TaskID 随行复制）；完整行=%#v", got.TurnID, got)
	}
}

// 旧数据/无回合号行：TurnID 缺席（omitempty），前端退回既有识别链，不得造空串身份。
func TestProjectConversationEventsTurnIDAbsentForLegacyRows(t *testing.T) {
	events := []protocol.TranscriptEvent{
		{Seq: 2, Role: "user", Content: "legacy"},
	}
	messages := ProjectConversationEvents(events, ConversationProjectionPolicy{})
	if len(messages) != 1 {
		t.Fatalf("messages = %#v, want 1", messages)
	}
	if messages[0].TurnID != "" {
		t.Fatalf("旧数据行 TurnID 应为空（omitempty），实际 %q", messages[0].TurnID)
	}
}
