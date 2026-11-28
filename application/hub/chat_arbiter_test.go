package hub_test

import (
	"testing"

	"github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// chat_arbiter_test.go —— D4 仲裁判据（S04/S05/S07 的判定核）：
//   群聊未 @ = silent_ledger（零唤醒零 LLM）；@ 按出现顺序唤醒；@all 展开成员表；
//   对人说话不唤醒 Dot；直聊/传唤永远唤醒 owner；未 @ 不揽活铁律在此钉死。

func groupSession() dto.ChatSessionView {
	return dto.ChatSessionView{
		SessionID:        "cs-group",
		Kind:             dto.DotChatKindGroup,
		OwnerDotID:       "dot-owner",
		CoordinatorDotID: "dot-lead",
		Members:          []string{"dot-owner", "dot-lead", "dot-b"},
	}
}

func TestResolveChatTurnGroupSilentWithoutMention(t *testing.T) {
	decision := hub.ResolveChatTurn(groupSession(), nil)
	if decision.Action != hub.ChatTurnSilentLedger || len(decision.WakeDots) != 0 {
		t.Fatalf("群聊未 @ 必须静默记账（不揽活铁律）：%+v", decision)
	}
	// 对人说话（human 点名）同样不唤醒 Dot。
	human := []dto.MentionRef{{TargetKind: dto.MentionTargetHuman, DisplayName: "Alice"}}
	if decision := hub.ResolveChatTurn(groupSession(), human); decision.Action != hub.ChatTurnSilentLedger {
		t.Fatalf("human 点名不得唤醒 Dot：%+v", decision)
	}
}

func TestResolveChatTurnGroupWakesMentionedInOrder(t *testing.T) {
	mentions := []dto.MentionRef{
		{TargetKind: dto.MentionTargetDot, TargetID: "dot-b"},
		{TargetKind: dto.MentionTargetDot, TargetID: "dot-owner"},
		{TargetKind: dto.MentionTargetDot, TargetID: "dot-b"}, // 重复去重
	}
	decision := hub.ResolveChatTurn(groupSession(), mentions)
	if decision.Action != hub.ChatTurnWake {
		t.Fatalf("显式 @ 必须唤醒：%+v", decision)
	}
	if len(decision.WakeDots) != 2 || decision.WakeDots[0] != "dot-b" || decision.WakeDots[1] != "dot-owner" {
		t.Fatalf("@ 顺序必须保持（串行接力）： %v", decision.WakeDots)
	}
}

func TestResolveChatTurnAllExpandsMembership(t *testing.T) {
	decision := hub.ResolveChatTurn(groupSession(), []dto.MentionRef{{TargetKind: dto.MentionTargetAll}})
	if decision.Action != hub.ChatTurnWake {
		t.Fatalf("@all 必须唤醒：%+v", decision)
	}
	want := []string{"dot-owner", "dot-lead", "dot-b"}
	for i, id := range want {
		if decision.WakeDots[i] != id {
			t.Fatalf("@all 应按成员表顺序展开：%v", decision.WakeDots)
		}
	}
}

func TestResolveChatTurnDirectAndA2AAlwaysWake(t *testing.T) {
	direct := dto.ChatSessionView{SessionID: "cs-dm", Kind: dto.DotChatKindDirect, OwnerDotID: "dot-owner"}
	if decision := hub.ResolveChatTurn(direct, nil); decision.Action != hub.ChatTurnWake ||
		decision.WakeDots[0] != "dot-owner" {
		t.Fatalf("直聊没有沉默语义：%+v", decision)
	}
	a2a := dto.ChatSessionView{SessionID: "cs-a2a", Kind: dto.DotChatKindDotA2A, OwnerDotID: "dot-a"}
	if decision := hub.ResolveChatTurn(a2a, nil); decision.Action != hub.ChatTurnWake {
		t.Fatalf("传唤会话永远唤醒：%+v", decision)
	}
}
