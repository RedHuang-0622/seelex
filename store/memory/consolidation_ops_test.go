package memory

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestApplyBatchWithCursorsAndSemilatticePersistence(t *testing.T) {
	ctx := context.Background()
	baseDir := t.TempDir()

	// 第一批写入 + 推进 s1=20, s2=10
	receipts, state, err := ApplyBatchWithCursors(ctx, baseDir, ScopeProject, []Change{
		{
			Scope:           ScopeProject,
			ID:              "m-001",
			Action:          ActionAdd,
			Title:           "电商初始化",
			Body:            "初始化电商系统，订单时间采用 string 存储",
			Kind:            KindDecision,
			SourceKind:      dto.MemorySourceSession,
			ConsolidationID: "cons-001",
			OrderKey:        dto.RationalKey{P: 1, Q: 1},
			SourceRef:       dto.MemorySourceRef{SessionID: "s1", EventFrom: 1, EventTo: 20},
		},
		{
			Scope:           ScopeProject,
			ID:              "m-002",
			Action:          ActionAdd,
			Title:           "支付网关",
			Body:            "接入 Stripe 与支付宝\n支持幂等回调",
			Kind:            KindFact,
			SourceKind:      dto.MemorySourceSession,
			ConsolidationID: "cons-001",
			OrderKey:        dto.RationalKey{P: 2, Q: 1},
			SourceRef:       dto.MemorySourceRef{SessionID: "s2", EventFrom: 1, EventTo: 10},
		},
	}, map[string]uint64{"s1": 20, "s2": 10})
	if err != nil {
		t.Fatalf("ApplyBatchWithCursors #1: %v", err)
	}
	if len(receipts) != 2 {
		t.Fatalf("receipts len = %d, want 2", len(receipts))
	}
	if state.LeftCursors["s1"] != 20 || state.LeftCursors["s2"] != 10 {
		t.Fatalf("unexpected cursors after batch #1: %+v", state.LeftCursors)
	}
	if state.LastConsolidationID != "cons-001" {
		t.Fatalf("LastConsolidationID = %q, want cons-001", state.LastConsolidationID)
	}

	// 验证 memory_index.json 已生成且闭区间非重叠
	loaded, idx, err := LoadWithIndex(baseDir, ScopeProject)
	if err != nil {
		t.Fatalf("LoadWithIndex: %v", err)
	}
	if len(loaded.Entries) != 2 || len(idx.Entries) != 2 {
		t.Fatalf("loaded entries = %d, idx entries = %d", len(loaded.Entries), len(idx.Entries))
	}
	if loaded.Entries[0].LineFrom != 1 || loaded.Entries[0].LineTo != 1 {
		t.Fatalf("m-001 range = [%d,%d], want [1,1]", loaded.Entries[0].LineFrom, loaded.Entries[0].LineTo)
	}
	if loaded.Entries[1].LineFrom != 2 || loaded.Entries[1].LineTo != 3 {
		t.Fatalf("m-002 range = [%d,%d], want [2,3]", loaded.Entries[1].LineFrom, loaded.Entries[1].LineTo)
	}

	// 第二批：使用 Stern-Brocot Mediant 在 m-001(1/1) 与 m-002(2/1) 之间插入 m-003(3/2)，
	// 同时故意传入倒退水位 s1=5，验证并半格 max 绝不倒退。
	midKey := Mediant(dto.RationalKey{P: 1, Q: 1}, dto.RationalKey{P: 2, Q: 1})
	_, state2, err := ApplyBatchWithCursors(ctx, baseDir, ScopeProject, []Change{
		{
			Scope:           ScopeProject,
			ID:              "m-003",
			Action:          ActionAdd,
			Title:           "插槽条目",
			Body:            "通过法里中位数插入中间",
			Kind:            KindGotcha,
			SourceKind:      dto.MemorySourceSession,
			ConsolidationID: "cons-002",
			OrderKey:        midKey,
		},
	}, map[string]uint64{"s1": 5, "s3": 42})
	if err != nil {
		t.Fatalf("ApplyBatchWithCursors #2: %v", err)
	}
	if state2.LeftCursors["s1"] != 20 || state2.LeftCursors["s2"] != 10 || state2.LeftCursors["s3"] != 42 {
		t.Fatalf("semilattice cursor regression: %+v", state2.LeftCursors)
	}

	// 验证 MEMORY.md 按 OrderKey 排序（m-001 -> m-003 -> m-002）
	mdBytes, err := os.ReadFile(MarkdownPath(baseDir, ScopeProject))
	if err != nil {
		t.Fatalf("read MEMORY.md: %v", err)
	}
	md := string(mdBytes)
	i1 := strings.Index(md, "## m-001")
	i3 := strings.Index(md, "## m-003")
	i2 := strings.Index(md, "## m-002")
	if !(i1 >= 0 && i1 < i3 && i3 < i2) {
		t.Fatalf("expected OrderKey order m-001 < m-003 < m-002 in MEMORY.md:\n%s", md)
	}

	// ReadLineRange 与 SearchInRange
	ranged, err := ReadLineRange(baseDir, ScopeProject, 2, 3)
	if err != nil || len(ranged) != 1 || ranged[0].ID != "m-002" {
		t.Fatalf("ReadLineRange(2,3) = (%+v, %v), want [m-002]", ranged, err)
	}
	searchRes, err := SearchInRange(baseDir, ScopeProject, dto.MemoryRangeQuery{
		LineFrom: 1,
		LineTo:   3,
		Contains: "Stripe",
	})
	if err != nil || len(searchRes.Entries) != 1 || searchRes.Entries[0].ID != "m-002" {
		t.Fatalf("SearchInRange = (%+v, %v), want [m-002]", searchRes, err)
	}
}

func TestAppendRefOnlyAndMarkNeedsRecheck(t *testing.T) {
	ctx := context.Background()
	baseDir := t.TempDir()

	if _, err := Apply(baseDir, Change{
		Scope:      ScopeGlobal,
		ID:         "ps-rule",
		Action:     ActionAdd,
		Title:      "PowerShell 5.1 规则",
		Body:       "不支持 && 串联",
		SourceKind: dto.MemorySourceL1Promotion,
		Refs:       []string{"project:ws1:m-001"},
	}); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	// AppendRefOnly 追加第二来源
	if _, err := AppendRefOnly(ctx, baseDir, ScopeGlobal, "ps-rule", "project:ws2:m-009"); err != nil {
		t.Fatalf("AppendRefOnly: %v", err)
	}
	// 重复追加幂等
	if _, err := AppendRefOnly(ctx, baseDir, ScopeGlobal, "ps-rule", "project:ws2:m-009"); err != nil {
		t.Fatalf("AppendRefOnly idempotent: %v", err)
	}

	state, err := Load(baseDir, ScopeGlobal)
	if err != nil || len(state.Entries) != 1 {
		t.Fatalf("Load: %+v err=%v", state, err)
	}
	if len(state.Entries[0].Refs) != 2 {
		t.Fatalf("Refs = %v, want 2 refs", state.Entries[0].Refs)
	}

	// MarkNeedsRecheck 按前缀标脏
	marked, err := MarkNeedsRecheck(ctx, baseDir, ScopeGlobal, []string{"project:ws1:"})
	if err != nil {
		t.Fatalf("MarkNeedsRecheck: %v", err)
	}
	if len(marked) != 1 || marked[0] != "ps-rule" {
		t.Fatalf("marked = %v, want [ps-rule]", marked)
	}
	state, err = Load(baseDir, ScopeGlobal)
	if err != nil || !state.Entries[0].NeedsRecheck {
		t.Fatalf("expected NeedsRecheck=true, got %+v err=%v", state.Entries, err)
	}
}

func TestRollbackConsolidationRestoresExactBytesAndIndex(t *testing.T) {
	ctx := context.Background()
	baseDir := t.TempDir()

	if _, err := Apply(baseDir, Change{
		Scope:  ScopeProject,
		ID:     "base-1",
		Action: ActionAdd,
		Title:  "Base",
		Body:   "Original content",
	}); err != nil {
		t.Fatalf("Apply base-1: %v", err)
	}
	beforeMD, err := os.ReadFile(MarkdownPath(baseDir, ScopeProject))
	if err != nil {
		t.Fatalf("read before MEMORY.md: %v", err)
	}
	beforeSum := sha256.Sum256(beforeMD)

	_, _, err = ApplyBatchWithCursors(ctx, baseDir, ScopeProject, []Change{
		{
			Scope:           ScopeProject,
			ID:              "base-1",
			Action:          ActionUpdate,
			Title:           "Base Revised",
			Body:            "Revised content",
			ConsolidationID: "cons-rb-1",
			Revision:        2,
			RevisedBy:       "new-2",
			RevisionReason:  "conflict",
		},
		{
			Scope:           ScopeProject,
			ID:              "new-2",
			Action:          ActionAdd,
			Title:           "New",
			Body:            "Added by consolidation",
			ConsolidationID: "cons-rb-1",
		},
	}, map[string]uint64{"s1": 10})
	if err != nil {
		t.Fatalf("ApplyBatchWithCursors: %v", err)
	}

	rb, err := RollbackConsolidation(ctx, baseDir, ScopeProject, "cons-rb-1")
	if err != nil {
		t.Fatalf("RollbackConsolidation: %v", err)
	}
	if rb.ConsolidationID != "cons-rb-1" || rb.AppendedRows != 2 {
		t.Fatalf("unexpected rollback receipt: %+v", rb)
	}
	afterMD, err := os.ReadFile(MarkdownPath(baseDir, ScopeProject))
	if err != nil {
		t.Fatalf("read after MEMORY.md: %v", err)
	}
	if sha256.Sum256(afterMD) != beforeSum {
		t.Fatalf("MEMORY.md mismatch after RollbackConsolidation")
	}

	_, idx, err := LoadWithIndex(baseDir, ScopeProject)
	if err != nil || len(idx.Entries) != 1 || idx.Entries[0].ID != "base-1" {
		t.Fatalf("index not rebuilt after rollback: %+v err=%v", idx, err)
	}
}

func TestLegacyLedgerBackwardCompatibility(t *testing.T) {
	baseDir := t.TempDir()
	if err := os.MkdirAll(Dir(baseDir, ScopeProject), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	legacy := `{"seq":1,"id":"old-1","action":"add","title":"Legacy Title","body":"Legacy body with postgres","created_at":"2026-01-01T00:00:00Z"}` + "\n"
	if err := os.WriteFile(LedgerPath(baseDir, ScopeProject), []byte(legacy), 0o600); err != nil {
		t.Fatalf("write legacy ledger: %v", err)
	}

	state, idx, err := LoadWithIndex(baseDir, ScopeProject)
	if err != nil {
		t.Fatalf("LoadWithIndex legacy: %v", err)
	}
	if len(state.Entries) != 1 {
		t.Fatalf("entries len = %d, want 1", len(state.Entries))
	}
	e := state.Entries[0]
	if e.TermMask == 0 || isZeroMinHash(e.MinHash) {
		t.Fatalf("legacy entry should have computed TermMask and MinHash on Fold")
	}
	res, err := idx.SearchInRange(dto.MemoryRangeQuery{Contains: "postgres"})
	if err != nil || len(res.Entries) != 1 || res.Entries[0].ID != "old-1" {
		t.Fatalf("SearchInRange on legacy ledger = (%+v, %v)", res, err)
	}
}

func TestReportPersistenceAndConcurrentWrites(t *testing.T) {
	ctx := context.Background()
	baseDir := t.TempDir()

	// 空目录 LastReport 返回 nil, nil
	last, err := LastReport(baseDir, ScopeProject)
	if err != nil || last != nil {
		t.Fatalf("empty LastReport = (%+v, %v), want (nil, nil)", last, err)
	}

	for i := 1; i <= 3; i++ {
		if err := AppendReport(ctx, baseDir, ScopeProject, dto.MemoryConsolidationReport{
			ConsolidationID: fmt.Sprintf("c-%03d", i),
			Scope:           ScopeProject,
			WarmCacheHit:    true,
			Added:           []string{fmt.Sprintf("e-%d", i)},
			FinishedAt:      time.Now().UTC(),
		}); err != nil {
			t.Fatalf("AppendReport #%d: %v", i, err)
		}
	}
	list, err := ListReports(baseDir, ScopeProject, 2)
	if err != nil || len(list) != 2 || list[0].ConsolidationID != "c-003" || list[1].ConsolidationID != "c-002" {
		t.Fatalf("ListReports(2) = (%+v, %v)", list, err)
	}
	last, err = LastReport(baseDir, ScopeProject)
	if err != nil || last == nil || last.ConsolidationID != "c-003" {
		t.Fatalf("LastReport = (%+v, %v)", last, err)
	}

	// 并发 OS 文件锁写压测（8 goroutines）
	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			_, _, wErr := ApplyBatchWithCursors(ctx, baseDir, ScopeProject, []Change{{
				Scope:  ScopeProject,
				ID:     fmt.Sprintf("conc-%02d", id),
				Action: ActionAdd,
				Title:  fmt.Sprintf("Concurrent %d", id),
				Body:   "written under OS lock",
			}}, map[string]uint64{fmt.Sprintf("s-%d", id): uint64(id + 1)})
			if wErr != nil {
				errCh <- wErr
			}
		}(g)
	}
	wg.Wait()
	close(errCh)
	for wErr := range errCh {
		t.Fatalf("concurrent ApplyBatchWithCursors failed: %v", wErr)
	}
	state, err := Load(baseDir, ScopeProject)
	if err != nil || len(state.Entries) != 8 {
		t.Fatalf("after concurrent writes: entries=%d err=%v", len(state.Entries), err)
	}
}
