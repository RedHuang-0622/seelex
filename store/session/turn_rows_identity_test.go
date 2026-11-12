package session

// turn_rows_identity_test.go — 宿主直跑回合的行也要带提交身份（M1 红测先行）。
//
// 宿主直路（EngineTurnRunner 兜底分支）落盘时只有 input/reply 正文；没有
// client_msg_ids，快照/冷恢复读回的用户行同样没有身份，前端乐观行认领退化。
// TurnConversation 必须把身份带进 Rows() 的用户行。

import (
	"testing"
)

func TestTurnConversationRowsCarryClientMsgIDs(t *testing.T) {
	turn := TurnConversation{
		SessionID: "sess-identity", TurnID: "turn-1",
		Input: "看看这个仓库，是干啥的", Reply: "", ReplyKnown: false,
		ClientMsgIDs: []string{"cmid-host-1"},
	}
	rows := turn.Rows()
	if len(rows) != 1 {
		t.Fatalf("未确认答复的回合落了 %d 行，want 1（只落用户那一行）", len(rows))
	}
	if len(rows[0].ClientMsgIDs) != 1 || rows[0].ClientMsgIDs[0] != "cmid-host-1" {
		t.Fatalf("宿主直路用户行丢掉了 client_msg_ids：%v（身份随行落盘，不许在投影处丢失）", rows[0].ClientMsgIDs)
	}
}
