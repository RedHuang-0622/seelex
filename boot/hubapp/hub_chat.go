package hubapp

import (
	"context"
	"fmt"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	chatstore "github.com/RedHuang-0622/seelex/store/chatsession"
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
