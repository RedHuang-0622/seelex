package memory

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestDreamRollbackRestoresExactMarkdownBytes(t *testing.T) {
	baseDir := t.TempDir()

	// 1. 写入初始记忆：b（将被 update）、c（将被 remove）、d（保持不变）
	if _, err := Apply(baseDir, Change{
		Scope:  ScopeProject,
		ID:     "b-item",
		Action: ActionAdd,
		Title:  "Initial B",
		Body:   "Original body for B",
		Tags:   []string{"core", "build"},
		Source: "manual",
	}); err != nil {
		t.Fatalf("add b-item: %v", err)
	}
	if _, err := Apply(baseDir, Change{
		Scope:  ScopeProject,
		ID:     "c-item",
		Action: ActionAdd,
		Title:  "Initial C",
		Body:   "Original body for C",
		Tags:   []string{"legacy"},
		Source: "manual",
	}); err != nil {
		t.Fatalf("add c-item: %v", err)
	}
	if _, err := Apply(baseDir, Change{
		Scope:  ScopeProject,
		ID:     "d-item",
		Action: ActionAdd,
		Title:  "Initial D",
		Body:   "Untouched body for D",
		Source: "manual",
	}); err != nil {
		t.Fatalf("add d-item: %v", err)
	}

	mdPath := MarkdownPath(baseDir, ScopeProject)
	beforeMD, err := os.ReadFile(mdPath)
	if err != nil {
		t.Fatalf("read before MEMORY.md: %v", err)
	}
	beforeSum := sha256.Sum256(beforeMD)

	beforeRows, err := readRows(LedgerPath(baseDir, ScopeProject))
	if err != nil {
		t.Fatalf("read before rows: %v", err)
	}

	// 2. 执行一次含 add + update + remove 的 Dream 批次
	const dreamID = "dream-20261124-001"
	ev := []Evidence{{SessionID: "sess-1", FromTurn: 1, ToTurn: 3, Quote: "verified in build"}}
	if _, err := Apply(baseDir, Change{
		Scope:      ScopeProject,
		ID:         "a-item",
		Action:     ActionAdd,
		Title:      "Dream Added A",
		Body:       "New fact from dream",
		Tags:       []string{"dream"},
		Source:     "dream",
		Origin:     OriginDream,
		DreamID:    dreamID,
		Kind:       KindGotcha,
		Confidence: ConfidenceObserved,
		Evidence:   ev,
	}); err != nil {
		t.Fatalf("dream add a-item: %v", err)
	}
	if _, err := Apply(baseDir, Change{
		Scope:      ScopeProject,
		ID:         "b-item",
		Action:     ActionUpdate,
		Title:      "Dream Updated B",
		Body:       "Updated body for B",
		Tags:       []string{"dream"},
		Source:     "dream",
		Origin:     OriginDream,
		DreamID:    dreamID,
		Kind:       KindDecision,
		Confidence: ConfidenceObserved,
		Evidence:   ev,
	}); err != nil {
		t.Fatalf("dream update b-item: %v", err)
	}
	if _, err := Apply(baseDir, Change{
		Scope:   ScopeProject,
		ID:      "c-item",
		Action:  ActionRemove,
		Source:  "dream",
		Origin:  OriginDream,
		DreamID: dreamID,
	}); err != nil {
		t.Fatalf("dream remove c-item: %v", err)
	}

	duringMD, err := os.ReadFile(mdPath)
	if err != nil {
		t.Fatalf("read during MEMORY.md: %v", err)
	}
	if sha256.Sum256(duringMD) == beforeSum {
		t.Fatalf("expected MEMORY.md to change during dream batch")
	}

	// 3. 整批回滚
	receipt, err := RollbackDream(baseDir, ScopeProject, dreamID)
	if err != nil {
		t.Fatalf("RollbackDream: %v", err)
	}
	if receipt.AppendedRows != 3 {
		t.Fatalf("expected 3 appended rollback rows, got %d", receipt.AppendedRows)
	}

	afterMD, err := os.ReadFile(mdPath)
	if err != nil {
		t.Fatalf("read after MEMORY.md: %v", err)
	}
	afterSum := sha256.Sum256(afterMD)
	if afterSum != beforeSum {
		t.Fatalf("MEMORY.md SHA-256 mismatch after rollback:\nbefore:\n%s\nafter:\n%s", beforeMD, afterMD)
	}

	afterRows, err := readRows(LedgerPath(baseDir, ScopeProject))
	if err != nil {
		t.Fatalf("read after rows: %v", err)
	}
	if len(afterRows) <= len(beforeRows)+3 {
		t.Fatalf("expected append-only ledger growth: before=%d, after=%d", len(beforeRows), len(afterRows))
	}
}

func TestDreamCompactLedgerPreservesRenderBytes(t *testing.T) {
	baseDir := t.TempDir()

	// 先写入两条基础条目以初始化目录与账本
	if _, err := Apply(baseDir, Change{
		Scope:  ScopeProject,
		ID:     "alpha",
		Action: ActionAdd,
		Title:  "Alpha",
		Body:   "Initial alpha",
		Tags:   []string{"t1"},
	}); err != nil {
		t.Fatalf("add alpha: %v", err)
	}
	if _, err := Apply(baseDir, Change{
		Scope:      ScopeProject,
		ID:         "gamma",
		Action:     ActionAdd,
		Title:      "Gamma Inferred",
		Body:       "Inferred gamma",
		Origin:     OriginDream,
		DreamID:    "d-gamma",
		Kind:       KindFact,
		Confidence: ConfidenceInferred,
		Evidence:   []Evidence{{SessionID: "s1", FromTurn: 1, ToTurn: 1, Quote: "q"}},
	}); err != nil {
		t.Fatalf("add gamma: %v", err)
	}

	// 追加 3,400 次 update 到账本，模拟长期运行逼近 MaxFoldRows
	ledgerPath := LedgerPath(baseDir, ScopeProject)
	f, err := os.OpenFile(ledgerPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("open ledger for bulk append: %v", err)
	}
	now := time.Now().UTC()
	for i := 1; i <= 3400; i++ {
		row := Row{
			Seq:       uint64(2 + i),
			ID:        "alpha",
			Action:    ActionUpdate,
			Title:     "Alpha",
			Body:      fmt.Sprintf("Alpha body revision %d", i),
			Tags:      []string{"t1"},
			CreatedAt: now,
		}
		b, err := json.Marshal(row)
		if err != nil {
			f.Close()
			t.Fatalf("marshal bulk row: %v", err)
		}
		if _, err := f.Write(append(b, '\n')); err != nil {
			f.Close()
			t.Fatalf("write bulk row: %v", err)
		}
	}
	f.Close()

	// 再走一次正常 Apply 刷新 MEMORY.md
	if _, err := Apply(baseDir, Change{
		Scope:  ScopeProject,
		ID:     "beta",
		Action: ActionAdd,
		Title:  "Beta",
		Body:   "Beta body",
	}); err != nil {
		t.Fatalf("add beta: %v", err)
	}

	beforeMD, err := os.ReadFile(MarkdownPath(baseDir, ScopeProject))
	if err != nil {
		t.Fatalf("read before MEMORY.md: %v", err)
	}

	receipt, err := CompactLedger(baseDir, ScopeProject)
	if err != nil {
		t.Fatalf("CompactLedger: %v", err)
	}
	if receipt.BeforeRows != 3403 {
		t.Fatalf("expected BeforeRows=3403, got %d", receipt.BeforeRows)
	}
	if receipt.AfterRows != 3 {
		t.Fatalf("expected AfterRows=3, got %d", receipt.AfterRows)
	}
	if !strings.HasSuffix(receipt.ArchivePath, ".archive") {
		t.Fatalf("expected archive path ending in .archive, got %q", receipt.ArchivePath)
	}
	if _, err := os.Stat(receipt.ArchivePath); err != nil {
		t.Fatalf("expected archive file to exist: %v", err)
	}

	afterMD, err := os.ReadFile(MarkdownPath(baseDir, ScopeProject))
	if err != nil {
		t.Fatalf("read after MEMORY.md: %v", err)
	}
	if string(afterMD) != string(beforeMD) {
		t.Fatalf("MEMORY.md changed after CompactLedger:\nbefore:\n%s\nafter:\n%s", beforeMD, afterMD)
	}

	state, err := Load(baseDir, ScopeProject)
	if err != nil {
		t.Fatalf("Load after compact: %v", err)
	}
	if state.Rows != 3 || len(state.Entries) != 3 {
		t.Fatalf("expected 3 rows and 3 entries after compact, got rows=%d entries=%d", state.Rows, len(state.Entries))
	}
}

func TestInboxRenderAndDefaultSearchFilter(t *testing.T) {
	baseDir := t.TempDir()
	ev := []Evidence{{SessionID: "s1", FromTurn: 2, ToTurn: 4, Quote: "observed quote"}}

	if _, err := Apply(baseDir, Change{
		Scope:      ScopeProject,
		ID:         "obs-1",
		Action:     ActionAdd,
		Title:      "Build tags rule",
		Body:       "Always pass gui tag when building desktop",
		Origin:     OriginDream,
		DreamID:    "dream-1",
		Kind:       KindDecision,
		Confidence: ConfidenceObserved,
		Evidence:   ev,
	}); err != nil {
		t.Fatalf("add obs-1: %v", err)
	}
	if _, err := Apply(baseDir, Change{
		Scope:      ScopeProject,
		ID:         "inf-1",
		Action:     ActionAdd,
		Title:      "Build tags guess",
		Body:       "Maybe pass extra tags when building",
		Origin:     OriginDream,
		DreamID:    "dream-1",
		Kind:       KindGotcha,
		Confidence: ConfidenceInferred,
		Evidence:   ev,
	}); err != nil {
		t.Fatalf("add inf-1: %v", err)
	}

	mdBytes, err := os.ReadFile(MarkdownPath(baseDir, ScopeProject))
	if err != nil {
		t.Fatalf("read MEMORY.md: %v", err)
	}
	md := string(mdBytes)
	const inboxHeader = "## 待确认（Dream 推断，未生效）"
	obsIdx := strings.Index(md, "## obs-1")
	inboxIdx := strings.Index(md, inboxHeader)
	infIdx := strings.Index(md, "inf-1")
	if obsIdx < 0 || inboxIdx < 0 || infIdx < 0 {
		t.Fatalf("missing expected sections in MEMORY.md:\n%s", md)
	}
	if !(obsIdx < inboxIdx && inboxIdx < infIdx) {
		t.Fatalf("expected obs-1 before inbox header and inf-1 inside inbox:\n%s", md)
	}
	if strings.Contains(md, baseDir) {
		t.Fatalf("MEMORY.md must not contain absolute baseDir")
	}

	state, err := Load(baseDir, ScopeProject)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	// 默认 Search 必须过滤 inferred 条目
	hits, err := Search(state, "Build tags", 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 1 || hits[0].ID != "obs-1" {
		t.Fatalf("expected only obs-1 in default Search, got %+v", hits)
	}

	// 显式 includeInbox=true 时应返回两条
	allHits, err := SearchWithOptions(state, "Build tags", 10, true)
	if err != nil {
		t.Fatalf("SearchWithOptions(includeInbox=true): %v", err)
	}
	if len(allHits) != 2 {
		t.Fatalf("expected 2 hits with includeInbox=true, got %d", len(allHits))
	}
}
