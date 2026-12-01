package hubapp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/backend/tool/dotchat"
	toolmemory "github.com/RedHuang-0622/seelex/backend/tool/memory"
	"github.com/RedHuang-0622/seelex/contract/dto"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// hub_chat_ownership_test.go —— Batch 1 红测：chat:<id> 绑定 + 成员变更同步 session_ownership。
//
// 验证：
//  1. Create / Invite / Summon / Leave（含 S25 Owner 顺位继承）/ Delete 原子同步：
//     - store/workspace 的 chat:<session_id> 绑定
//     - Hub SessionIndex 休眠索引行
//     - 各成员 dots/<dot_id>/session_ownership.{jsonl,json}
//  2. 未跑 Dream 前，成员直接调用 dotchat 三阶检索全部放行；退群后或非成员立即报 not_in_jurisdiction；
//  3. BindMaster 幂等建档默认私聊 s-<dot_id> 并绑定 chat:s-<dot_id>（不再写回 dot:<dot_id>），且 Limit() == 0。

type stubToolRuntime struct {
	handlers map[string]func(context.Context, string) (string, error)
}

func (s *stubToolRuntime) RegisterTool(name, _ string, _ map[string]interface{}, handler func(context.Context, string) (string, error)) {
	if s.handlers == nil {
		s.handlers = map[string]func(context.Context, string) (string, error){}
	}
	s.handlers[name] = handler
}

type stubTranscriptReader struct {
	rows map[string][]dotchat.TranscriptRow
}

func (s *stubTranscriptReader) Rows(sessionID string) ([]dotchat.TranscriptRow, error) {
	return s.rows[sessionID], nil
}

func TestChatSessionLifecycleSyncsBindingsIndexAndOwnership(t *testing.T) {
	dataRoot := t.TempDir()
	ctx := context.Background()
	idx := apphub.NewMemoryIndex()
	chat := newHubChatPortWithIndex(dataRoot, idx)
	dotStore := storedot.New()

	// 1. Create 群聊：Owner=dot-fe, Coordinator=dot-lead, Member=dot-be
	group, err := chat.Create(ctx, apphub.ChatCreateInput{
		Kind:             "group",
		Title:            "登录联调群",
		OwnerDotID:       "dot-fe",
		CoordinatorDotID: "dot-lead",
		Members:          []string{"dot-fe", "dot-lead", "dot-be"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// 验证 workspace 绑定 = chat:<session_id>
	ws, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatalf("open workspace repo: %v", err)
	}
	if bound, ok := ws.SessionWorkspace(group.SessionID); !ok || bound.ID != storeroot.ChatSessionProject(group.SessionID) {
		t.Fatalf("Create 后 workspace 绑定应为 %s，实得 ok=%v ws=%+v", storeroot.ChatSessionProject(group.SessionID), ok, bound)
	}
	// 验证 SessionIndex 休眠索引行存在
	if _, err := idx.Get(ctx, group.SessionID); err != nil {
		t.Fatalf("Create 后 SessionIndex 应存在 %s: %v", group.SessionID, err)
	}
	// 验证所有权角色与权限立即就位（无需跑 Dream）
	assertOwnershipRole(t, dotStore, dataRoot, "dot-fe", group.SessionID, storedot.RoleOwner)
	assertOwnershipRole(t, dotStore, dataRoot, "dot-lead", group.SessionID, storedot.RoleCoordinator)
	assertOwnershipRole(t, dotStore, dataRoot, "dot-be", group.SessionID, storedot.RoleMember)

	// 未跑 Dream 前，立刻调 dotchat 三阶检索：成员放行、非成员拒绝 not_in_jurisdiction
	rt := &stubToolRuntime{}
	dotchat.RegisterTools(rt, dotchat.Deps{
		Ownership: dotStore,
		DataRoot:  dataRoot,
		Transcripts: &stubTranscriptReader{rows: map[string][]dotchat.TranscriptRow{
			group.SessionID: {{Seq: 1, MessageID: "m-1", Role: "user", Sender: "Alice", Text: "登录接口字段用 access_token"}},
		}},
	})
	grepArgs, _ := json.Marshal(map[string]any{"session_ids": []string{group.SessionID}, "pattern": "access_token"})
	if _, err := rt.handlers["dot_chat_grep"](toolmemory.WithDotConversation(ctx, "dot-be"), string(grepArgs)); err != nil {
		t.Fatalf("未跑 Dream 前成员调用 dot_chat_grep 应放行: %v", err)
	}
	if _, err := rt.handlers["dot_chat_grep"](toolmemory.WithDotConversation(ctx, "dot-outsider"), string(grepArgs)); err == nil || !strings.Contains(err.Error(), "not_in_jurisdiction") {
		t.Fatalf("非成员调用 dot_chat_grep 应报 not_in_jurisdiction，实得: %v", err)
	}

	// 2. Invite 新成员 dot-qa
	if _, err := chat.Invite(ctx, group.SessionID, "dot-fe", "dot-qa", "member"); err != nil {
		t.Fatalf("Invite: %v", err)
	}
	assertOwnershipRole(t, dotStore, dataRoot, "dot-qa", group.SessionID, storedot.RoleMember)
	if _, err := rt.handlers["dot_chat_grep"](toolmemory.WithDotConversation(ctx, "dot-qa"), string(grepArgs)); err != nil {
		t.Fatalf("Invite 后新成员调用 dot_chat_grep 应放行: %v", err)
	}

	// 3. Summon a2a：双边所有权 + chat:<id> 绑定 + SessionIndex
	a2a, err := chat.Summon(ctx, "dot-fe", "dot-dba", "查一下索引")
	if err != nil {
		t.Fatalf("Summon: %v", err)
	}
	assertOwnershipRole(t, dotStore, dataRoot, "dot-fe", a2a.SessionID, storedot.RoleOwner)
	assertOwnershipRole(t, dotStore, dataRoot, "dot-dba", a2a.SessionID, storedot.RoleMember)
	if _, err := idx.Get(ctx, a2a.SessionID); err != nil {
		t.Fatalf("Summon 后 SessionIndex 应存在 %s: %v", a2a.SessionID, err)
	}

	// 4. Leave（S25 Owner 退群）：dot-fe 退场，dot-lead 顺位继承 owner
	afterLeave, err := chat.Leave(ctx, group.SessionID, "dot-fe")
	if err != nil {
		t.Fatalf("Leave(owner): %v", err)
	}
	if afterLeave.OwnerDotID != "dot-lead" {
		t.Fatalf("S25 顺位继承期望 dot-lead，实得 %q", afterLeave.OwnerDotID)
	}
	assertNoOwnership(t, dotStore, dataRoot, "dot-fe", group.SessionID)
	assertOwnershipRole(t, dotStore, dataRoot, "dot-lead", group.SessionID, storedot.RoleOwner)
	if _, err := rt.handlers["dot_chat_grep"](toolmemory.WithDotConversation(ctx, "dot-fe"), string(grepArgs)); err == nil || !strings.Contains(err.Error(), "not_in_jurisdiction") {
		t.Fatalf("退群后原成员调用 dot_chat_grep 应报 not_in_jurisdiction，实得: %v", err)
	}

	// 5. Delete：由新 Owner dot-lead 删除，所有残留成员退场、SessionIndex 删除
	if err := chat.Delete(ctx, group.SessionID, "dot-lead"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	assertNoOwnership(t, dotStore, dataRoot, "dot-lead", group.SessionID)
	assertNoOwnership(t, dotStore, dataRoot, "dot-be", group.SessionID)
	assertNoOwnership(t, dotStore, dataRoot, "dot-qa", group.SessionID)
	if _, err := idx.Get(ctx, group.SessionID); err == nil {
		t.Fatalf("Delete 后 SessionIndex 不应再保留 %s", group.SessionID)
	}
}

func TestBindMasterUsesChatBindingAndZeroLimit(t *testing.T) {
	dataRoot := t.TempDir()
	ctx := context.Background()
	reg := newHubDotRegistry(dataRoot, 0)
	if got := reg.Limit(); got != 0 {
		t.Fatalf("Limit() 应为 0（不设身份数上限），实得 %d", got)
	}
	view, err := reg.Create(ctx, dto.DotSpec{Name: "atlas"}, "")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sessionID := dto.DotConversationSessionID(view.ID)
	if _, err := reg.BindMaster(ctx, view.ID, sessionID); err != nil {
		t.Fatalf("BindMaster: %v", err)
	}
	ws, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	bound, ok := ws.SessionWorkspace(sessionID)
	if !ok || bound.ID != storeroot.ChatSessionProject(sessionID) {
		t.Fatalf("BindMaster 必须绑定 %s（禁止旧 dot:），实得 ok=%v ws=%+v", storeroot.ChatSessionProject(sessionID), ok, bound)
	}
	// 默认私聊 s-<dot_id> 已建档且有所有权行
	chat := newHubChatPort(dataRoot)
	cs, found, err := chat.Get(ctx, sessionID)
	if err != nil || !found || cs.OwnerDotID != view.ID {
		t.Fatalf("BindMaster 后默认私聊应已在 store/chatsession 建档: found=%v cs=%+v err=%v", found, cs, err)
	}
	assertOwnershipRole(t, storedot.New(), dataRoot, view.ID, sessionID, storedot.RoleOwner)
}

func assertOwnershipRole(t *testing.T, s *storedot.Store, dataRoot, dotID, sessionID, wantRole string) {
	t.Helper()
	rows, err := s.ListOwnership(dataRoot, dotID)
	if err != nil {
		t.Fatalf("ListOwnership(%s): %v", dotID, err)
	}
	for _, row := range rows {
		if row.SessionID == sessionID {
			if row.Role != wantRole {
				t.Fatalf("dot %s 在 %s 的角色 = %q，期望 %q", dotID, sessionID, row.Role, wantRole)
			}
			return
		}
	}
	t.Fatalf("dot %s 缺少会话 %s 的所有权行（现有 %d 条）", dotID, sessionID, len(rows))
}

func assertNoOwnership(t *testing.T, s *storedot.Store, dataRoot, dotID, sessionID string) {
	t.Helper()
	rows, err := s.ListOwnership(dataRoot, dotID)
	if err != nil {
		t.Fatalf("ListOwnership(%s): %v", dotID, err)
	}
	for _, row := range rows {
		if row.SessionID == sessionID {
			t.Fatalf("dot %s 退场后不应再持有会话 %s 的所有权行", dotID, sessionID)
		}
	}
}
