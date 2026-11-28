package hub

import (
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// chat_arbiter.go —— 群聊回合仲裁的**唯一判据**（v30 D4，S04/S05/S07 的判定核；
// docs/arch/dots-v2-session-centric-im.md §1.4 伪代码 1 的 ResolveWakeDots）。
//
// 铁律（§0.5）：群聊中用户未显式 @ 的消息只计入共享上下文，任何普通 Dot 严禁
// 私自抢答或私自揽活；显式 @（或 @all）才唤醒。直聊/传唤会话没有"沉默"语义
// ——两端就是为彼此而开，永远唤醒。

// ChatTurnAction 是仲裁结论词表（封闭）。
const (
	// ChatTurnWake：需要 Dot 响应——按既有 Wake + DeliverTurn 链投递。
	ChatTurnWake = "wake"
	// ChatTurnSilentLedger：群聊未 @ 任何 Dot——只写 pending_context 缓冲
	//（零唤醒、零 LLM），下次唤醒时宿主首步归并。
	ChatTurnSilentLedger = "silent_ledger"
)

// ChatTurnDecision 是一次聊天回合的仲裁结论。
type ChatTurnDecision struct {
	Action string
	// WakeDots 是需要响应的 Dot（按 @ 出现顺序去重；@all 展开为成员表顺序）。
	// silent_ledger 时为空。
	WakeDots []string
}

// ResolveChatTurn 仲裁一次聊天会话回合。mentions 来自回合输入的 Dot 段
// （结构化 @；GUI/驱动按 DotTurnContext.Mentions 透传）。
func ResolveChatTurn(session dto.ChatSessionView, mentions []dto.MentionRef) ChatTurnDecision {
	switch session.Kind {
	case dto.DotChatKindDirect, dto.DotChatKindDotA2A:
		// 直聊/传唤：永远唤醒 owner（没有"未 @ 就沉默"的语义）。
		return ChatTurnDecision{Action: ChatTurnWake, WakeDots: []string{session.OwnerDotID}}
	case dto.DotChatKindGroup:
	default:
		// 未知形态：结构性拒绝语义交给 handler；判据层按最保守处理（唤醒 owner）。
		return ChatTurnDecision{Action: ChatTurnWake, WakeDots: []string{session.OwnerDotID}}
	}
	wake := orderedWakeDots(session, mentions)
	if len(wake) == 0 {
		return ChatTurnDecision{Action: ChatTurnSilentLedger}
	}
	return ChatTurnDecision{Action: ChatTurnWake, WakeDots: wake}
}

// orderedWakeDots 折叠 @ 点名：dot 点名按出现顺序去重；all 展开为成员表顺序；
// human 点名不唤醒 Dot（对用户说话不需要 Dot 响应）；空 @ = 空。
func orderedWakeDots(session dto.ChatSessionView, mentions []dto.MentionRef) []string {
	seen := map[string]struct{}{}
	var out []string
	appendDot := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	for _, mention := range mentions {
		switch mention.TargetKind {
		case dto.MentionTargetDot:
			appendDot(mention.TargetID)
		case dto.MentionTargetAll:
			for _, member := range session.Members {
				appendDot(member)
			}
		case dto.MentionTargetHuman:
			// 对人说话：不唤醒 Dot。
		}
	}
	return out
}
