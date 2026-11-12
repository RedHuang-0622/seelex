package session_runtime

import (
	"testing"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// TestProjectConversationEventsCarriesClientMsgIDs 钉住"用户行的提交身份跟着行走"
// （M1 红测先行）：冷恢复/历史窗口回读都只经过这一条唯一投影，client_msg_ids 若
// 在这里丢掉，快照里的权威用户行就没有身份，前端乐观行认领退化为正文猜测、
// 且终态被吞时回收被抑制——重复气泡滞留到会话切换。
func TestProjectConversationEventsCarriesClientMsgIDs(t *testing.T) {
	messages := ProjectConversationEvents([]protocol.TranscriptEvent{
		{Seq: 2, Role: "user", Kind: "user_input", Content: "看看这个仓库，是干啥的",
			ClientMsgIDs: []string{"cmid-1", "cmid-2"}},
		{Seq: 3, Role: "assistant", Kind: "llm", Content: "这是仓库综述"},
	}, ConversationProjectionPolicy{})
	if len(messages) != 2 {
		t.Fatalf("messages = %#v", messages)
	}
	got := messages[0]
	if len(got.ClientMsgIDs) != 2 || got.ClientMsgIDs[0] != "cmid-1" {
		t.Fatalf("用户行的提交身份 = %#v（身份随行落盘也随行投影，不许在唯一投影处丢失）", got.ClientMsgIDs)
	}
	// 助手行不背提交身份（身份只属于促成这条消息的用户提交）。
	if assistant := messages[1]; len(assistant.ClientMsgIDs) != 0 {
		t.Fatalf("助手行不该带提交身份: %#v", assistant.ClientMsgIDs)
	}
}
