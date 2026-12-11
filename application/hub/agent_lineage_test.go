package hub

import (
	"context"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件钉住「会话从属关系」的唯一判据（docs/2026-12-11-a2a-agent-actions/plan.md）：
//
//	所属对象   = SessionEntry.ParentSessionID（索引派生、持久化）
//	所管理对象 = 索引里 ParentSessionID==父 的行 + 父行 Subsessions 投影
//
// 三个纯函数是同一套判据的唯一实现：祖先链、是否后代、子对象计数。
// 它们只读索引，不写任何东西，也不参与调度。

func lineageIndex(t *testing.T, entries ...contracthub.SessionEntry) *MemoryIndex {
	t.Helper()
	index := NewMemoryIndex()
	for _, entry := range entries {
		if err := index.Put(context.Background(), entry); err != nil {
			t.Fatalf("索引 Put %s: %v", entry.SessionID, err)
		}
	}
	return index
}

func lineageEntry(sessionID, parentSessionID string) contracthub.SessionEntry {
	return contracthub.SessionEntry{
		SessionID:       sessionID,
		ParentSessionID: parentSessionID,
		State:           contracthub.SessionStateDormant,
		UpdatedAt:       time.Unix(0, 0).UTC(),
	}
}

// TestAncestorsWalksParentChain —— 祖先链按“最近在前”上溯，根会话没有祖先。
func TestAncestorsWalksParentChain(t *testing.T) {
	index := lineageIndex(t,
		lineageEntry("root", ""),
		lineageEntry("mid", "root"),
		lineageEntry("leaf", "mid"),
	)
	got := Ancestors(index, "leaf", 0)
	want := []string{"mid", "root"}
	if len(got) != len(want) {
		t.Fatalf("Ancestors(leaf) = %v，期望 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Ancestors(leaf) = %v，期望 %v", got, want)
		}
	}
	if ancestors := Ancestors(index, "root", 0); len(ancestors) != 0 {
		t.Fatalf("根会话不该有祖先: %v", ancestors)
	}
	if ancestors := Ancestors(index, "never-existed", 0); len(ancestors) != 0 {
		t.Fatalf("不在索引里的会话不该有祖先: %v", ancestors)
	}
}

// TestAncestorsStopsOnCycleAndDepth —— 脏数据成环时不许死循环；深度有硬上限。
func TestAncestorsStopsOnCycleAndDepth(t *testing.T) {
	cycle := lineageIndex(t,
		lineageEntry("a", "b"),
		lineageEntry("b", "a"),
	)
	got := Ancestors(cycle, "a", 0)
	if len(got) != 1 || got[0] != "b" {
		t.Fatalf("成环祖先链 = %v，期望只走到 [b] 就停（防环）", got)
	}

	long := NewMemoryIndex()
	previous := ""
	for i := 0; i < 40; i++ {
		sessionID := "chain-" + itoa(i)
		if err := long.Put(context.Background(), lineageEntry(sessionID, previous)); err != nil {
			t.Fatal(err)
		}
		previous = sessionID
	}
	if depth := len(Ancestors(long, previous, 0)); depth != MaxLineageDepth {
		t.Fatalf("未显式给深度时祖先链长 = %d，期望硬上限 %d", depth, MaxLineageDepth)
	}
	if depth := len(Ancestors(long, previous, 3)); depth != 3 {
		t.Fatalf("显式深度 3 时祖先链长 = %d，期望 3", depth)
	}
}

// TestIsDescendantUsesParentChain —— requester 必须在目标会话的祖先链上。
func TestIsDescendantUsesParentChain(t *testing.T) {
	index := lineageIndex(t,
		lineageEntry("root", ""),
		lineageEntry("mid", "root"),
		lineageEntry("leaf", "mid"),
		lineageEntry("sibling", "root"),
	)
	cases := []struct {
		name      string
		child     string
		requester string
		want      bool
	}{
		{"直接父", "leaf", "mid", true},
		{"祖父", "leaf", "root", true},
		{"兄弟越权", "leaf", "sibling", false},
		{"自己不是自己的后代", "leaf", "leaf", false},
		{"空 requester 不参与判定", "leaf", "", false},
		{"目标不存在", "ghost", "root", false},
	}
	for _, test := range cases {
		if got := IsDescendant(index, test.child, test.requester); got != test.want {
			t.Fatalf("%s: IsDescendant(%q,%q) = %v，期望 %v",
				test.name, test.child, test.requester, got, test.want)
		}
	}
}

// TestIsDescendantUnderstandsSubsessions —— 子进程原本不是 session.create 建的：
// 它可能不在索引里（或只有一行没写父链），但父行的 Subsessions 投影里有它。
// 子进程的 session id 与 sub_id 是同一个字面量（boot/sessiondapp 的 SubSessionID）。
func TestIsDescendantUnderstandsSubsessions(t *testing.T) {
	parent := lineageEntry("parent", "")
	parent.Subsessions = []contracthub.SubsessionSummary{{
		SubsessionIdentity: contracthub.SubsessionIdentity{SubID: "sub-9"},
	}}
	grand := lineageEntry("grand", "parent")
	grand.Subsessions = []contracthub.SubsessionSummary{{
		SubsessionIdentity: contracthub.SubsessionIdentity{SubID: "sub-deep"},
	}}
	index := lineageIndex(t, parent, grand)

	if !IsDescendant(index, "sub-9", "parent") {
		t.Fatal("父行 Subsessions 里的子进程必须被认作 parent 的后代（subsession 兼容分支）")
	}
	if !IsDescendant(index, "sub-deep", "parent") {
		t.Fatal("后代行名下的子进程也必须被认作 requester 的后代")
	}
	if IsDescendant(index, "sub-9", "grand") {
		t.Fatal("兄弟行下的子进程不是 requester 的后代")
	}

	// 子进程自己先在索引里落了一行（host.register 只写 session_id），但父链在父行的
	// Subsessions 投影里：兼容分支仍要判得出来——否则真实宿主的子会话永远越权。
	registered := lineageEntry("sub-9", "")
	index = lineageIndex(t, parent, grand, registered)
	if !IsDescendant(index, "sub-9", "parent") {
		t.Fatal("已 register 但父链只在 Subsessions 投影里的子进程也必须可判定")
	}
}

// TestChildrenCountAddsIndexRowsAndSubsessions —— 配额计数 = 索引里的子行 + 父行投影。
func TestChildrenCountAddsIndexRowsAndSubsessions(t *testing.T) {
	parent := lineageEntry("parent", "")
	parent.Subsessions = []contracthub.SubsessionSummary{
		{SubsessionIdentity: contracthub.SubsessionIdentity{SubID: "sub-1"}},
		{SubsessionIdentity: contracthub.SubsessionIdentity{SubID: "sub-2"}},
		{SubsessionIdentity: contracthub.SubsessionIdentity{SubID: "sub-3"}},
	}
	index := lineageIndex(t,
		parent,
		lineageEntry("worker-a", "parent"),
		lineageEntry("worker-b", "parent"),
		lineageEntry("unrelated", ""),
	)
	if count := ChildrenCount(index, "parent"); count != 5 {
		t.Fatalf("ChildrenCount(parent) = %d，期望 2 行 + 3 条投影 = 5", count)
	}
	if count := ChildrenCount(index, "unrelated"); count != 0 {
		t.Fatalf("ChildrenCount(unrelated) = %d，期望 0", count)
	}
	if count := ChildrenCount(index, "ghost"); count != 0 {
		t.Fatalf("ChildrenCount(ghost) = %d，期望 0", count)
	}
}

// itoa 避免为一个测试引入 strconv（本包其它测试也不需要）。
func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := make([]byte, 0, 4)
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}
