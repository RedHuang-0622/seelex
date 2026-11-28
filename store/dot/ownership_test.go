package dot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ownership_test.go —— M1 主观所有权摘要与 LRU+TTL 热脏池的判据
// （docs/arch/dots-v2-session-centric-im.md §1.2 裁决 1/2、S10/S11）：
//   - OwnershipHash 是确权唯一键：sha256(dot_id + session_id + role)，逐字稳定；
//   - 每个参会 Dot 在自己的 session_ownership.{jsonl,json} 里维护**主观视角**
//     Digest（仅供跨会话查询工具读取，禁入聊天前缀——零注入门禁在宿主层钉）；
//   - 未巩固热会话按「HeadHash != DigestHash 且 LastTouchedAt 在 TTL 内且位于
//     LRU Top-K」纳入候选；Dream 刷新后立即移出脏池。

func TestOwnershipHashIsStableAndRoleSensitive(t *testing.T) {
	a := ComputeOwnershipHash("dot-1", "cs-1", RoleOwner)
	if a == "" || len(a) != 64 {
		t.Fatalf("OwnershipHash 应是 sha256 hex（64 字符）：%q", a)
	}
	if a != ComputeOwnershipHash("dot-1", "cs-1", RoleOwner) {
		t.Fatal("同输入必须同 hash（确定性）")
	}
	if a == ComputeOwnershipHash("dot-1", "cs-1", RoleMember) {
		t.Fatal("role 参与判据：不同角色不得同 hash")
	}
	if ComputeOwnershipHash("dot-1", "cs-1", RoleOwner) == ComputeOwnershipHash("dot-2", "cs-1", RoleOwner) {
		t.Fatal("dot 维度必须参与 hash（跨 Dot 不共摘要）")
	}
}

func TestOwnershipAppendFoldAndDigestUpdate(t *testing.T) {
	dataRoot := t.TempDir()
	store := New()

	rec := Ownership{
		DotID: "dot-1", SessionID: "cs-a", Role: RoleOwner,
		Grants:   []string{GrantRead, GrantSpeak, GrantDispatch},
		Recorded: true,
	}
	if err := store.AppendOwnership(dataRoot, rec); err != nil {
		t.Fatalf("AppendOwnership: %v", err)
	}
	rows, err := store.ListOwnership(dataRoot, "dot-1")
	if err != nil {
		t.Fatalf("ListOwnership: %v", err)
	}
	if len(rows) != 1 || rows[0].SessionID != "cs-a" {
		t.Fatalf("折叠读回不符：%+v", rows)
	}
	if rows[0].OwnershipHash != ComputeOwnershipHash("dot-1", "cs-a", RoleOwner) {
		t.Fatalf("折叠行缺确定性 OwnershipHash：%+v", rows[0])
	}

	// 主观 Digest 原子更新：hash/watermark/摘要一次落定（唯一摘要写入口）。
	if err := store.UpdateOwnershipDigest(dataRoot, "dot-1", "cs-a",
		"hash-abc", 42, "从后端管家视角：该会话敲定了登录超时=30 分钟的口径"); err != nil {
		t.Fatalf("UpdateOwnershipDigest: %v", err)
	}
	rows, _ = store.ListOwnership(dataRoot, "dot-1")
	if rows[0].DigestContentHash != "hash-abc" || rows[0].DigestWatermarkSeq != 42 ||
		!strings.Contains(rows[0].SubjectiveDreamDigest, "登录超时") {
		t.Fatalf("主观 Digest 未落盘：%+v", rows[0])
	}

	// 物理形状：追加账本 + 原子折叠表都在 dots/<id>/ 下。
	for _, name := range []string{"session_ownership.jsonl", "session_ownership.json"} {
		if _, err := os.Stat(filepath.Join(dataRoot, "dots", "dot-1", name)); err != nil {
			t.Fatalf("缺 %s: %v", name, err)
		}
	}

	// 词表封闭：未知 role / grants 显式拒绝。
	if err := store.AppendOwnership(dataRoot, Ownership{DotID: "dot-1", SessionID: "cs-b", Role: "boss"}); err == nil {
		t.Fatal("未知 role 应显式拒绝")
	}
}

func TestSelectHotDirtySessionsLRUTTLAndDigestEscape(t *testing.T) {
	now := time.Now().UTC()
	lookup := func(sessionID string) (string, uint64, bool) {
		// 每个会话当前 head hash 都 != 旧 digest hash（脏），cs-fresh 已被 Dream 刷新（不脏）。
		return "head-" + sessionID, 10, true
	}
	records := make([]Ownership, 0, 17)
	for i := 0; i < 15; i++ {
		rec := Ownership{
			DotID: "dot-1", SessionID: "cs-old-" + string(rune('a'+i)),
			Role: RoleOwner, Recorded: true,
			LastTouchedAt: now.Add(-time.Duration(i+1) * time.Hour),
		}
		if i%3 == 0 {
			// 每 3 条有一条超 TTL（26h/29h/32h…）：必须滑出候选池。
			rec.LastTouchedAt = now.Add(-26*time.Hour - time.Duration(i)*time.Hour)
		}
		records = append(records, rec)
	}
	fresh := Ownership{DotID: "dot-1", SessionID: "cs-fresh", Role: RoleOwner, Recorded: true,
		DigestContentHash: "head-cs-fresh", LastTouchedAt: now} // Dream 刚刷新 → 移出脏池
	records = append(records, fresh)

	selected := SelectHotDirtySessions(records, lookup, now, 24*time.Hour, 8)
	if len(selected) != 8 {
		t.Fatalf("LRU Top-K 应恰为 8（超容量滑出）：got %d", len(selected))
	}
	for _, rec := range selected {
		if rec.SessionID == "cs-fresh" {
			t.Fatal("DigestHash == HeadHash 的已巩固会话不得入脏池（Dream 刷新即出池）")
		}
		if now.Sub(rec.LastTouchedAt) > 24*time.Hour {
			t.Fatalf("超 TTL 会话混入候选池：%s（LastTouchedAt=%s）", rec.SessionID, rec.LastTouchedAt)
		}
	}
	// 最近活跃优先（LRU 语义：越新越靠前）。
	if !selected[0].LastTouchedAt.After(selected[len(selected)-1].LastTouchedAt) {
		t.Fatal("候选池未按最近活跃排序")
	}
}
