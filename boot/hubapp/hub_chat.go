package hubapp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	chatstore "github.com/RedHuang-0622/seelex/store/chatsession"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// hub_chat.go —— 聊天会话面（v30 D4）的板侧装配：仲裁要的只读索引 +
// 静默记账旁路缓冲。判据归属（与 hub_dots.go 同一分工）：结构不变式在
// store/chatsession，仲裁在 application/hub.ResolveChatTurn，本文件只做
// 数据根定位与形状翻译。

// hubChatPort 是 apphub.ChatSessionLookup + ChatContextBuffer 的真实现
// （同一份数据根，两个窄口共用一个装配）。
type hubChatPort struct {
	store    *chatstore.Store
	dots     *storedot.Store
	index    apphub.SessionIndex
	dataRoot string
}

// newHubChatPort 装配聊天面（dataRoot = 数据根）。
func newHubChatPort(dataRoot string) *hubChatPort {
	return newHubChatPortWithIndex(dataRoot, nil)
}

// newHubChatPortWithIndex 装配聊天面并接入 Hub SessionIndex（用于同步休眠索引行）。
func newHubChatPortWithIndex(dataRoot string, index apphub.SessionIndex) *hubChatPort {
	return &hubChatPort{
		store:    chatstore.New(),
		dots:     storedot.New(),
		index:    index,
		dataRoot: dataRoot,
	}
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
func (p *hubChatPort) Create(ctx context.Context, input apphub.ChatCreateInput) (dto.ChatSessionView, error) {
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
	if err := syncChatSessionBindingsAndOwnership(ctx, p.dataRoot, p.index, p.dots, session, nil, false); err != nil {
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
func (p *hubChatPort) Invite(ctx context.Context, sessionID, actorDotID, dotID, role string) (dto.ChatSessionView, error) {
	session, err := p.store.Invite(p.dataRoot, sessionID, actorDotID, dotID, role)
	if err != nil {
		return dto.ChatSessionView{}, err
	}
	if err := syncChatSessionBindingsAndOwnership(ctx, p.dataRoot, p.index, p.dots, session, nil, false); err != nil {
		return dto.ChatSessionView{}, err
	}
	return chatSessionViewOf(session), nil
}

// Leave 成员退群（owner 退群触发顺位继承 S25）。
func (p *hubChatPort) Leave(ctx context.Context, sessionID, dotID string) (dto.ChatSessionView, error) {
	session, err := p.store.Leave(p.dataRoot, sessionID, dotID)
	if err != nil {
		return dto.ChatSessionView{}, err
	}
	if err := syncChatSessionBindingsAndOwnership(ctx, p.dataRoot, p.index, p.dots, session, []string{dotID}, false); err != nil {
		return dto.ChatSessionView{}, err
	}
	return chatSessionViewOf(session), nil
}

// Summon 传唤另一 Dot（S08）：新建或**确定性复用**同对 Dot 的 dot_a2a 会话
// （ID = cs-a2a-<hash(caller|target 按字典序)>；同对 Dot 反复传唤归入同一条
// 协作会话，历史可追溯）。传唤会话 owner = 发起方。
func (p *hubChatPort) Summon(ctx context.Context, callerDotID, targetDotID, openingLine string) (dto.ChatSessionView, error) {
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
	if existing, found, getErr := p.store.Get(p.dataRoot, sessionID); getErr == nil && found {
		if err := syncChatSessionBindingsAndOwnership(ctx, p.dataRoot, p.index, p.dots, existing, nil, false); err != nil {
			return dto.ChatSessionView{}, err
		}
		return chatSessionViewOf(existing), nil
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
	if err := syncChatSessionBindingsAndOwnership(ctx, p.dataRoot, p.index, p.dots, session, nil, false); err != nil {
		return dto.ChatSessionView{}, err
	}
	return chatSessionViewOf(session), nil
}

// Delete 删除聊天会话（S03 管辖权：owner 可删；member = guest_cannot_delete；
// 非成员 = not_in_jurisdiction）。
func (p *hubChatPort) Delete(ctx context.Context, sessionID, actorDotID string) error {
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
	if err := p.store.Delete(p.dataRoot, sessionID); err != nil {
		return err
	}
	return syncChatSessionBindingsAndOwnership(ctx, p.dataRoot, p.index, p.dots, session, session.Members, true)
}

// syncChatSessionBindingsAndOwnership 是聊天会话元数据变更的唯一同步落点：
// 原子同步 ① store/workspace 的 chat:<session_id> 绑定、② Hub SessionIndex
// 休眠索引行、③ 各成员 dots/<dot_id>/session_ownership.{jsonl,json}。
func syncChatSessionBindingsAndOwnership(
	ctx context.Context,
	dataRoot string,
	index apphub.SessionIndex,
	dotStore *storedot.Store,
	session chatstore.Session,
	removedDotIDs []string,
	deleted bool,
) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if dotStore == nil {
		dotStore = storedot.New()
	}
	sessionID := strings.TrimSpace(session.SessionID)
	if sessionID == "" {
		return nil
	}
	workspaces, wsErr := storeworkspace.NewRepoWithStore(dataRoot)
	if wsErr != nil {
		return fmt.Errorf("hubchat: 打开工作区索引失败: %w", wsErr)
	}
	if deleted {
		_ = workspaces.UnbindSession(sessionID)
		if index != nil {
			_ = index.Remove(ctx, sessionID)
		}
		seen := map[string]struct{}{}
		for _, id := range append(append([]string(nil), session.Members...), removedDotIDs...) {
			id = strings.TrimSpace(id)
			if id == "" {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			if err := dotStore.RemoveOwnership(dataRoot, id, sessionID); err != nil {
				return fmt.Errorf("hubchat: 退场所有权失败（dot=%s session=%s）: %w", id, sessionID, err)
			}
		}
		return nil
	}

	// ① workspace 绑定 chat:<session_id>
	if err := workspaces.BindSession(sessionID, storeroot.ChatSessionProject(sessionID)); err != nil {
		return fmt.Errorf("hubchat: 绑定聊天会话失败（session=%s）: %w", sessionID, err)
	}

	// ② Hub SessionIndex 休眠索引行（若已存在则保留活态，缺失时补一条 dormant 行）
	if index != nil {
		if _, getErr := index.Get(ctx, sessionID); getErr != nil {
			now := time.Now().UTC()
			if !session.LastActiveAt.IsZero() {
				now = session.LastActiveAt.UTC()
			}
			_ = index.Put(ctx, contracthub.SessionEntry{
				SessionID: sessionID,
				State:     contracthub.SessionStateDormant,
				Title:     strings.TrimSpace(session.Title),
				UpdatedAt: now,
			})
		}
	}

	// ③ 退场成员移除所有权，在册成员同步角色与权限（保留已有 DreamDigest）
	for _, removedID := range removedDotIDs {
		removedID = strings.TrimSpace(removedID)
		if removedID == "" {
			continue
		}
		if err := dotStore.RemoveOwnership(dataRoot, removedID, sessionID); err != nil {
			return fmt.Errorf("hubchat: 退场所有权失败（dot=%s session=%s）: %w", removedID, sessionID, err)
		}
	}
	for _, memberID := range session.Members {
		memberID = strings.TrimSpace(memberID)
		if memberID == "" {
			continue
		}
		role, grants := ownershipRoleAndGrants(session, memberID)
		rec := storedot.Ownership{
			DotID:     memberID,
			SessionID: sessionID,
			Role:      role,
			Grants:    grants,
			Recorded:  true,
		}
		// 若已有所有权行，保留已巩固的 SubjectiveDreamDigest / Watermark，避免成员变更冲掉摘要。
		if existingRows, listErr := dotStore.ListOwnership(dataRoot, memberID); listErr == nil {
			for _, row := range existingRows {
				if row.SessionID == sessionID {
					rec.DigestContentHash = row.DigestContentHash
					rec.DigestWatermarkSeq = row.DigestWatermarkSeq
					rec.SubjectiveDreamDigest = row.SubjectiveDreamDigest
					break
				}
			}
		}
		if err := dotStore.AppendOwnership(dataRoot, rec); err != nil {
			return fmt.Errorf("hubchat: 同步所有权失败（dot=%s session=%s）: %w", memberID, sessionID, err)
		}
	}
	return nil
}

// ownershipRoleAndGrants 按会话成员角色派生所有权角色与封闭权限集（唯一判据）。
func ownershipRoleAndGrants(session chatstore.Session, dotID string) (string, []string) {
	switch dotID {
	case session.OwnerDotID:
		return storedot.RoleOwner, []string{storedot.GrantRead, storedot.GrantSpeak, storedot.GrantDispatch, storedot.GrantManage}
	case session.CoordinatorDotID:
		return storedot.RoleCoordinator, []string{storedot.GrantRead, storedot.GrantSpeak, storedot.GrantDispatch, storedot.GrantManage}
	default:
		return storedot.RoleMember, []string{storedot.GrantRead, storedot.GrantSpeak}
	}
}

func chatMemberOf(session chatstore.Session, dotID string) bool {
	for _, member := range session.Members {
		if member == dotID {
			return true
		}
	}
	return false
}
