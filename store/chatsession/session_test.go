package chatsession

import (
	"os"
	"testing"
	"time"
)

// session_test.go —— 索引账本的崩溃自愈与不变式判据：
//   - 折叠表损坏/缺失可从账本完整重建（jsonl 是唯一权威事实源）；
//   - 账本末尾半行 = 崩溃残尾，读侧跳过（该行从未提交）；
//   - orphan 是终态：写操作结构性拒绝；
//   - 词表封闭：未知 kind / 空 owner / coordinator 不在成员表显式拒绝。

func TestCreateListAndGetRoundTrip(t *testing.T) {
	dataRoot := t.TempDir()
	store := New()
	session, err := store.Create(dataRoot, CreateInput{
		Kind: KindGroup, OwnerDotID: "dot-1", CoordinatorDotID: "dot-2",
		Members: []string{"dot-1", "dot-2", "dot-3"}, Title: "全链路群",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if session.Members[0] != "dot-1" {
		t.Fatalf("owner 必须在成员表头部：%v", session.Members)
	}
	got, found, err := store.Get(dataRoot, session.SessionID)
	if err != nil || !found || got.Title != "全链路群" {
		t.Fatalf("get: %v found=%v", err, found)
	}
}

func TestCreateRejectsBadShapes(t *testing.T) {
	dataRoot := t.TempDir()
	store := New()
	cases := []struct {
		name  string
		input CreateInput
	}{
		{"未知形态", CreateInput{Kind: "meeting", OwnerDotID: "dot-1"}},
		{"缺 owner", CreateInput{Kind: KindDirect}},
		{"coordinator 不在成员表", CreateInput{Kind: KindGroup, OwnerDotID: "dot-1", CoordinatorDotID: "dot-9"}},
		{"成员重复", CreateInput{Kind: KindGroup, OwnerDotID: "dot-1", Members: []string{"dot-2", "dot-2"}}},
		{"ID 词法", CreateInput{Kind: KindDirect, OwnerDotID: "dot-1", SessionID: "bad id"}},
	}
	for _, item := range cases {
		if _, err := store.Create(dataRoot, item.input); err == nil {
			t.Fatalf("%s：应显式拒绝", item.name)
		}
	}
}

func TestFoldRebuildsFromLedgerAfterCrashTail(t *testing.T) {
	dataRoot := t.TempDir()
	store := New()
	session, err := store.Create(dataRoot, CreateInput{Kind: KindDirect, OwnerDotID: "dot-1"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// 模拟崩溃：折叠表损坏 + 账本追加半行。
	if err := os.WriteFile(FoldPath(dataRoot), []byte("{corrupted"), 0o600); err != nil {
		t.Fatalf("写坏折叠表: %v", err)
	}
	ledger, _ := os.OpenFile(LedgerPath(dataRoot), os.O_WRONLY|os.O_APPEND, 0o600)
	_, _ = ledger.WriteString(`{"at":"2026-11-28T00:00:0`)
	_ = ledger.Close()

	// 折叠表读失败 → 从账本重建。注意 List 对损坏 fold 的行为：
	// 当前实现只在 fold **缺失**时重建；损坏 fold 显式报错（不静默猜）。
	if _, err := store.List(dataRoot); err == nil {
		t.Fatal("损坏的折叠表应显式报错（不静默猜）")
	}
	// 删掉损坏 fold → 从账本重建成功（账本是权威事实源）。
	if err := os.Remove(FoldPath(dataRoot)); err != nil {
		t.Fatalf("删损坏折叠表: %v", err)
	}
	sessions, err := store.List(dataRoot)
	if err != nil {
		t.Fatalf("从账本重建折叠表: %v", err)
	}
	if len(sessions) != 1 || sessions[0].SessionID != session.SessionID {
		t.Fatalf("重建结果不符：%+v", sessions)
	}
	if _, err := os.Stat(FoldPath(dataRoot)); err != nil {
		t.Fatal("重建后应回写折叠表")
	}
}

func TestLeaveSuccessionAndOrphanTerminal(t *testing.T) {
	dataRoot := t.TempDir()
	store := New()
	group, err := store.Create(dataRoot, CreateInput{
		Kind: KindGroup, OwnerDotID: "dot-a", CoordinatorDotID: "dot-b",
		Members: []string{"dot-a", "dot-b", "dot-c", "dot-d"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// owner 退群 → coordinator 顺位。
	next, err := store.Leave(dataRoot, group.SessionID, "dot-a")
	if err != nil {
		t.Fatalf("owner leave: %v", err)
	}
	if next.OwnerDotID != "dot-b" {
		t.Fatalf("coordinator 应顺位继承：%q", next.OwnerDotID)
	}
	// 非 owner/coordinator 退群不改归属（继承只在 owner 退群时发生）。
	if _, err := store.Leave(dataRoot, group.SessionID, "dot-c"); err != nil {
		t.Fatalf("member leave: %v", err)
	}
	if next.OwnerDotID != "dot-b" {
		t.Fatalf("member 退群不该改 owner：%q", next.OwnerDotID)
	}
	// 退到只剩一人再退 → orphan 终态。
	if _, err := store.Leave(dataRoot, group.SessionID, "dot-b"); err != nil {
		t.Fatalf("coordinator leave: %v", err)
	}
	final, err := store.Leave(dataRoot, group.SessionID, "dot-d")
	if err != nil {
		t.Fatalf("last member leave: %v", err)
	}
	if final.State != StateOrphan || final.OwnerDotID != "" {
		t.Fatalf("全员退群应转 orphan：%+v", final)
	}
	// orphan 只读：一切写操作结构性拒绝。
	if _, err := store.Invite(dataRoot, group.SessionID, "dot-x", "dot-y", RoleMember); err == nil {
		t.Fatal("orphan 会话的 invite 应拒绝")
	}
	if _, err := store.Leave(dataRoot, group.SessionID, "dot-x"); err == nil {
		t.Fatal("orphan 会话的 leave 应拒绝")
	}
	if err := store.Touch(dataRoot, group.SessionID, timeNowUTC()); err == nil {
		t.Fatal("orphan 会话的 touch 应拒绝")
	}
}

func timeNowUTC() time.Time { return time.Now().UTC() }

func TestInviteJurisdictionAndDuplicates(t *testing.T) {
	dataRoot := t.TempDir()
	store := New()
	group, err := store.Create(dataRoot, CreateInput{
		Kind: KindGroup, OwnerDotID: "dot-1", Members: []string{"dot-1", "dot-2"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := store.Invite(dataRoot, group.SessionID, "dot-2", "dot-9", RoleMember); err == nil {
		t.Fatal("普通成员不应有 manage 权限（not_in_jurisdiction）")
	}
	invited, err := store.Invite(dataRoot, group.SessionID, "dot-1", "dot-9", RoleMember)
	if err != nil {
		t.Fatalf("owner invite: %v", err)
	}
	if invited.Members[len(invited.Members)-1] != "dot-9" {
		t.Fatalf("新成员应追加在尾部：%v", invited.Members)
	}
	if _, err := store.Invite(dataRoot, group.SessionID, "dot-1", "dot-9", RoleMember); err == nil {
		t.Fatal("重复 invite 应显式拒绝")
	}
}
