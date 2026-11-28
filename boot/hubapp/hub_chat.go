package hubapp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	chatstore "github.com/RedHuang-0622/seelex/store/chatsession"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// hub_chat.go —— 聊天会话面（v30 D4）的板侧装配：仲裁要的只读索引 +
// 静默记账旁路缓冲。判据归属（与 hub_dots.go 同一分工）：结构不变式在
// store/chatsession，仲裁在 application/hub.ResolveChatTurn，本文件只做
// 数据根定位与形状翻译。

// hubChatPort 是 apphub.ChatSessionLookup + ChatContextBuffer 的真实现
// （同一份数据根，两个窄口共用一个装配）。
type hubChatPort struct {
	store    *chatstore.Store
	dataRoot string
}

// newHubChatPort 装配聊天面（dataRoot = 数据根）。
func newHubChatPort(dataRoot string) *hubChatPort {
	return &hubChatPort{store: chatstore.New(), dataRoot: dataRoot}
}

var (
	_ apphub.ChatSessionLookup = (*hubChatPort)(nil)
	_ apphub.ChatContextBuffer = (*hubChatPort)(nil)
)

// Get 读一条聊天会话（翻译成 dto 投影；防裸 id：Title/Owner 恒在）。
func (p *hubChatPort) Get(_ context.Context, sessionID string) (dto.ChatSessionView, bool, error) {
	session, found, err := p.store.Get(p.dataRoot, sessionID)
	if err != nil || !found {
		return dto.ChatSessionView{}, found, err
	}
	return chatSessionViewOf(session), true, nil
}

// Append 入账一条群聊静默消息（写 store/chatsession 的 pending_context 缓冲）。
func (p *hubChatPort) Append(_ context.Context, sessionID string, entry apphub.PendingChatEntry) error {
	if err := p.store.AppendPendingContext(p.dataRoot, sessionID, chatstore.PendingContextEntry{
		SenderName:           entry.SenderName,
		Text:                 entry.Text,
		QuoteSourceSessionID: entry.QuoteSourceSessionID,
		QuoteSourceMessageID: entry.QuoteSourceMessageID,
		QuoteExcerpt:         entry.QuoteExcerpt,
	}); err != nil {
		return fmt.Errorf("hubchat: 入账失败: %w", err)
	}
	return nil
}

// chatSessionViewOf 是 chatsession.Session → dto.ChatSessionView 的唯一投影。
func chatSessionViewOf(session chatstore.Session) dto.ChatSessionView {
	view := dto.ChatSessionView{
		SessionID:        session.SessionID,
		Kind:             dto.DotChatKind(session.Kind),
		Title:            session.Title,
		OwnerDotID:       session.OwnerDotID,
		CoordinatorDotID: session.CoordinatorDotID,
		Members:          append([]string(nil), session.Members...),
		CreatedAt:        session.CreatedAt.UTC().Format(time.RFC3339Nano),
		LastActiveAt:     session.LastActiveAt.UTC().Format(time.RFC3339Nano),
	}
	return view
}

// ── v30 D4/S03/S08：聊天会话写面（ChatSessionManager）─────────────────────────

// Create 建一条聊天会话（直聊/群聊；a2a 走 Summon 的确定性复用）。
func (p *hubChatPort) Create(_ context.Context, input apphub.ChatCreateInput) (dto.ChatSessionView, error) {
	session, err := p.store.Create(p.dataRoot, chatstore.CreateInput{
		Kind:             input.Kind,
		Title:            input.Title,
		OwnerDotID:       input.OwnerDotID,
		CoordinatorDotID: input.CoordinatorDotID,
		Members:          input.Members,
	})
	if err != nil {
		return dto.ChatSessionView{}, err
	}
	return chatSessionViewOf(session), nil
}

// List 读某 Dot 参与的全部聊天窗口。
func (p *hubChatPort) List(_ context.Context, dotID string) ([]dto.ChatSessionView, error) {
	sessions, err := p.store.ListForDot(p.dataRoot, dotID)
	if err != nil {
		return nil, err
	}
	out := make([]dto.ChatSessionView, 0, len(sessions))
	for _, session := range sessions {
		out = append(out, chatSessionViewOf(session))
	}
	return out, nil
}

// Invite 拉人进群（判据在 store/chatsession：owner/coordinator 才能 manage）。
func (p *hubChatPort) Invite(_ context.Context, sessionID, actorDotID, dotID, role string) (dto.ChatSessionView, error) {
	session, err := p.store.Invite(p.dataRoot, sessionID, actorDotID, dotID, role)
	if err != nil {
		return dto.ChatSessionView{}, err
	}
	return chatSessionViewOf(session), nil
}

// Leave 成员退群（owner 退群触发顺位继承 S25）。
func (p *hubChatPort) Leave(_ context.Context, sessionID, dotID string) (dto.ChatSessionView, error) {
	session, err := p.store.Leave(p.dataRoot, sessionID, dotID)
	if err != nil {
		return dto.ChatSessionView{}, err
	}
	return chatSessionViewOf(session), nil
}

// Summon 传唤另一 Dot（S08）：新建或**确定性复用**同对 Dot 的 dot_a2a 会话
// （ID = cs-a2a-<hash(caller|target 按字典序)>；同对 Dot 反复传唤归入同一条
// 协作会话，历史可追溯）。传唤会话 owner = 发起方。
func (p *hubChatPort) Summon(_ context.Context, callerDotID, targetDotID, openingLine string) (dto.ChatSessionView, error) {
	callerDotID = strings.TrimSpace(callerDotID)
	targetDotID = strings.TrimSpace(targetDotID)
	if callerDotID == "" || targetDotID == "" {
		return dto.ChatSessionView{}, errors.New("hubchat: summon 需要 caller_dot_id 与 target_dot_id")
	}
	if callerDotID == targetDotID {
		return dto.ChatSessionView{}, errors.New("hubchat: 不能传唤自己")
	}
	first, second := callerDotID, targetDotID
	if first > second {
		first, second = second, first
	}
	sessionID := "cs-a2a-" + storeroot.Hash(first+"\x00"+second)
	if _, found, getErr := p.store.Get(p.dataRoot, sessionID); getErr == nil && found {
		view, viewOK, viewErr := p.Get(context.Background(), sessionID)
		if viewErr != nil || !viewOK {
			return dto.ChatSessionView{}, fmt.Errorf("hubchat: a2a 会话 %q 索引读回失败", sessionID)
		}
		return view, nil
	}
	session, err := p.store.Create(p.dataRoot, chatstore.CreateInput{
		SessionID:  sessionID,
		Kind:       chatstore.KindDotA2A,
		Title:      "传唤：" + callerDotID + " → " + targetDotID,
		OwnerDotID: callerDotID,
		Members:    []string{targetDotID},
	})
	if err != nil {
		return dto.ChatSessionView{}, err
	}
	return chatSessionViewOf(session), nil
}

// Delete 删除聊天会话（S03 管辖权：owner 可删；member = guest_cannot_delete；
// 非成员 = not_in_jurisdiction）。
func (p *hubChatPort) Delete(_ context.Context, sessionID, actorDotID string) error {
	session, found, err := p.store.Get(p.dataRoot, sessionID)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("hubchat: 会话 %q 不存在", sessionID)
	}
	actorDotID = strings.TrimSpace(actorDotID)
	if !chatMemberOf(session, actorDotID) {
		return fmt.Errorf("%w: dot %q 不是会话 %q 的成员", errors.New(apphub.ChatRefusalNotInJurisdiction), actorDotID, sessionID)
	}
	if session.OwnerDotID != actorDotID {
		return fmt.Errorf("%w: dot %q 不是会话 %q 的 owner（member 删除请先请 owner 处理）",
			errors.New(apphub.ChatRefusalGuestCannotDelete), actorDotID, sessionID)
	}
	return p.store.Delete(p.dataRoot, sessionID)
}

func chatMemberOf(session chatstore.Session, dotID string) bool {
	for _, member := range session.Members {
		if member == dotID {
			return true
		}
	}
	return false
}
