package dot

import (
	"os"
	"sync"
	"testing"
)

// TestPointerTombstonesWhenSessionDeleted —— D5（docs/arch/dots-storage-jurisdiction.md §6）：
// 任务会话被删除后，指针不凭空消失，而是留下 session_gone 墓碑并同步更新所有权 KV。
func TestPointerTombstonesWhenSessionDeleted(t *testing.T) {
	dataRoot := t.TempDir()
	store := NewPointerStore()

	ptr, created, err := store.Register(dataRoot, "sess-task-1", "ws-1", "dot-a")
	if err != nil || !created {
		t.Fatalf("Register: created=%v err=%v", created, err)
	}
	if ptr.State != PointerStateActive {
		t.Fatalf("initial state = %q, want %q", ptr.State, PointerStateActive)
	}

	tombstone, changed, err := store.MarkSessionGone(dataRoot, "sess-task-1")
	if err != nil || !changed {
		t.Fatalf("MarkSessionGone: changed=%v err=%v", changed, err)
	}
	if tombstone.State != PointerStateSessionGone || tombstone.ID != ptr.ID {
		t.Fatalf("tombstone = %+v, want session_gone for %s", tombstone, ptr.ID)
	}

	// 再次查找仍能看到墓碑，且所有权 KV 与账本一致。
	found, ok, err := store.FindBySession(dataRoot, "sess-task-1")
	if err != nil || !ok || found.State != PointerStateSessionGone {
		t.Fatalf("FindBySession = %+v ok=%v err=%v", found, ok, err)
	}
	kv, err := store.ReadOwnerKV(dataRoot, "dot-a")
	if err != nil {
		t.Fatalf("ReadOwnerKV: %v", err)
	}
	rec, exists := kv.Pointers[ptr.ID]
	if !exists || rec.State != PointerStateSessionGone {
		t.Fatalf("owner KV 未同步墓碑：%+v", kv.Pointers)
	}

	// 墓碑状态下任何写操作都返回 pointer_not_active（客场地删仍优先返回 guest_cannot_delete）。
	if code := JurisdictionCodeOf(AuthorizePointerOp("dot-a", &found, PointerOpContinue)); code != RefusalPointerNotActive {
		t.Fatalf("owner continue on tombstone code = %q, want %q", code, RefusalPointerNotActive)
	}
	// 重复打墓碑幂等。
	if _, again, err := store.MarkSessionGone(dataRoot, "sess-task-1"); err != nil || again {
		t.Fatalf("second MarkSessionGone: changed=%v err=%v", again, err)
	}
}

// TestPointer100ConcurrentRegisterProducesSingleActive —— 并发派发门禁（§5）：
// 100 个 goroutine 同时为同一 session_id 登记指针，只产生 1 条 active 指针。
func TestPointer100ConcurrentRegisterProducesSingleActive(t *testing.T) {
	dataRoot := t.TempDir()
	store := NewPointerStore()

	const workers = 100
	var wg sync.WaitGroup
	ids := make([]string, workers)
	createdCount := 0
	var mu sync.Mutex

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ptr, created, err := store.Register(dataRoot, "sess-race", "ws-1", "dot-a")
			if err != nil {
				t.Errorf("worker %d Register: %v", idx, err)
				return
			}
			mu.Lock()
			ids[idx] = ptr.ID
			if created {
				createdCount++
			}
			mu.Unlock()
		}(i)
	}
	wg.Wait()

	if createdCount != 1 {
		t.Fatalf("createdCount = %d, want 1", createdCount)
	}
	first := ids[0]
	for i, id := range ids {
		if id == "" || id != first {
			t.Fatalf("worker %d got pointer id %q, want %q", i, id, first)
		}
	}
	listed, err := store.ListForDot(dataRoot, "dot-a")
	if err != nil || len(listed) != 1 {
		t.Fatalf("ListForDot = %d err=%v, want 1", len(listed), err)
	}
}

// TestPointerGrantsClosedVocabularyRejectsDelete —— grants 词表封闭：结构性禁止 delete。
func TestPointerGrantsClosedVocabularyRejectsDelete(t *testing.T) {
	dataRoot := t.TempDir()
	store := NewPointerStore()
	if _, _, err := store.Register(dataRoot, "sess-g", "ws-1", "dot-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Share(dataRoot, "dot-a", "sess-g", "dot-b", []string{GrantContinue, PointerOpDelete}); err == nil {
		t.Fatal("grants 包含 delete 时必须显式拒绝")
	}
	if _, err := store.Share(dataRoot, "dot-a", "sess-g", "dot-b", []string{"admin"}); err == nil {
		t.Fatal("未知 grant 动作必须显式拒绝")
	}
}

// TestPointerAuthorizationMatrix12Cells —— 行为矩阵（§4.1）：
// owner × guest × 无指针 × 4 动作（continue/end/delete/share）共 12 格。
func TestPointerAuthorizationMatrix12Cells(t *testing.T) {
	ptr := &Pointer{
		ID:        "ptr-1",
		SessionID: "sess-1",
		Owner:     "dot-owner",
		Grants:    map[string][]string{"dot-guest": {GrantContinue, GrantEnd}},
		State:     PointerStateActive,
	}
	cases := []struct {
		name     string
		caller   string
		ptr      *Pointer
		op       string
		wantCode string // "" 表示放行
	}{
		{"owner-continue", "dot-owner", ptr, PointerOpContinue, ""},
		{"owner-end", "dot-owner", ptr, PointerOpEnd, ""},
		{"owner-delete", "dot-owner", ptr, PointerOpDelete, ""},
		{"owner-share", "dot-owner", ptr, PointerOpShare, ""},

		{"guest-continue", "dot-guest", ptr, PointerOpContinue, ""},
		{"guest-end", "dot-guest", ptr, PointerOpEnd, ""},
		{"guest-delete", "dot-guest", ptr, PointerOpDelete, RefusalGuestCannotDelete},
		{"guest-share", "dot-guest", ptr, PointerOpShare, RefusalNotInJurisdiction},

		{"none-continue", "dot-stranger", nil, PointerOpContinue, RefusalNotInJurisdiction},
		{"none-end", "dot-stranger", nil, PointerOpEnd, RefusalNotInJurisdiction},
		{"none-delete", "dot-stranger", nil, PointerOpDelete, RefusalNotInJurisdiction},
		{"none-share", "dot-stranger", nil, PointerOpShare, RefusalNotInJurisdiction},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := AuthorizePointerOp(tc.caller, tc.ptr, tc.op)
			got := JurisdictionCodeOf(err)
			if got != tc.wantCode {
				t.Fatalf("AuthorizePointerOp(%s, %s) code=%q (err=%v), want %q", tc.caller, tc.op, got, err, tc.wantCode)
			}
		})
	}
}

// TestPointerCrashRecoveryTruncatedTailAndKVRebuild —— 崩溃恢复（§4.1 / §5）：
// 截断 jsonl 残尾 + 破坏 owner KV 后，fold 仍可读出权威状态并重建 KV。
func TestPointerCrashRecoveryTruncatedTailAndKVRebuild(t *testing.T) {
	dataRoot := t.TempDir()
	store := NewPointerStore()

	ptr, _, err := store.Register(dataRoot, "sess-crash", "ws-1", "dot-a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Share(dataRoot, "dot-a", "sess-crash", "dot-b", []string{GrantContinue, GrantEnd}); err != nil {
		t.Fatal(err)
	}

	// 模拟断电：向 jsonl 追加半行残尾，并把 owner KV 写坏。
	ledgerPath := PointerLedgerPath(dataRoot, "dot-a")
	file, err := os.OpenFile(ledgerPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.WriteString(`{"id":"ptr-broken","session_id":"half`)
	_ = file.Close()
	if err := os.WriteFile(PointerOwnerPath(dataRoot, "dot-a"), []byte(`{corrupt`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 读面以 jsonl fold 为准，容忍残尾。
	found, ok, err := store.FindBySession(dataRoot, "sess-crash")
	if err != nil || !ok || !found.HasGrant("dot-b", GrantContinue) {
		t.Fatalf("fold recovery failed: found=%+v ok=%v err=%v", found, ok, err)
	}

	// 重建 KV 后与 fold 一致。
	table, err := store.RebuildOwnerKV(dataRoot, "dot-a")
	if err != nil {
		t.Fatalf("RebuildOwnerKV: %v", err)
	}
	if rec, exists := table.Pointers[ptr.ID]; !exists || len(rec.Grants["dot-b"]) != 2 {
		t.Fatalf("rebuilt KV mismatch: %+v", table.Pointers)
	}
}

func TestPointerOrphanByOwnerIsReadOnly(t *testing.T) {
	dataRoot := t.TempDir()
	store := NewPointerStore()
	if _, _, err := store.Register(dataRoot, "sess-orp", "ws-1", "dot-a"); err != nil {
		t.Fatal(err)
	}
	n, err := store.OrphanByOwner(dataRoot, "dot-a")
	if err != nil || n != 1 {
		t.Fatalf("OrphanByOwner = %d err=%v, want 1", n, err)
	}
	found, ok, err := store.FindBySession(dataRoot, "sess-orp")
	if err != nil || !ok || found.State != PointerStateOrphan {
		t.Fatalf("FindBySession = %+v ok=%v err=%v", found, ok, err)
	}
	if code := JurisdictionCodeOf(AuthorizePointerOp("dot-a", &found, PointerOpContinue)); code != RefusalPointerNotActive {
		t.Fatalf("orphan continue code = %q, want %q", code, RefusalPointerNotActive)
	}
}
