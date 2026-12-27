package memoryeval

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/kernel/memory/consolidate"
	"github.com/RedHuang-0622/seelex/store/memory"
)

// EvalReport 是 BenchmarkReport 的类型别名，便于评估运行器与报告渲染器统一消费。
type EvalReport = BenchmarkReport

// DiagnosticStatus 标识单条评估用例的诊断分级。
type DiagnosticStatus string

const (
	StatusPass       DiagnosticStatus = "PASS"
	StatusBorderline DiagnosticStatus = "BORDERLINE"
	StatusFail       DiagnosticStatus = "FAIL"
)

// CaseDiagnostic 记录单条用例的逐例量化诊断明细，用于定位可优化的算法/工程弱点。
type CaseDiagnostic struct {
	CaseID    string           `json:"case_id"`
	Category  Category         `json:"category"`
	Language  Language         `json:"language"`
	Title     string           `json:"title"`
	Status    DiagnosticStatus `json:"status"`
	LatencyMs float64          `json:"latency_ms"`
	Summary   string           `json:"summary"`
	Details   string           `json:"details,omitempty"`
}

// RunSuite 将给定 BenchmarkSuite 的全部 7 大维度用例接入真实的 store/memory 与
// kernel/memory/consolidate 生产实现执行端到端离线评估，返回聚合报告与逐例诊断。
func RunSuite(suite BenchmarkSuite) (*EvalReport, []CaseDiagnostic, error) {
	if err := suite.Validate(); err != nil {
		return nil, nil, fmt.Errorf("memory_eval: invalid benchmark suite: %w", err)
	}

	tmpRoot, err := os.MkdirTemp("", "seelex-memory-eval-*")
	if err != nil {
		return nil, nil, fmt.Errorf("memory_eval: create temp root: %w", err)
	}
	defer os.RemoveAll(tmpRoot)

	ctx := context.Background()
	var (
		outcomes SuiteOutcomes
		diags    []CaseDiagnostic
	)

	// 1. Single-Session Recall
	for _, c := range suite.SingleSessionRecall {
		out, diag, runErr := runSingleSessionRecallCase(ctx, tmpRoot, c)
		if runErr != nil {
			return nil, nil, fmt.Errorf("case %s: %w", c.ID, runErr)
		}
		outcomes.SingleSessionRecall = append(outcomes.SingleSessionRecall, out)
		diags = append(diags, diag)
	}

	// 2. Temporal Conflict Update
	for _, c := range suite.TemporalConflictUpdate {
		out, diag, runErr := runTemporalConflictCase(ctx, tmpRoot, c)
		if runErr != nil {
			return nil, nil, fmt.Errorf("case %s: %w", c.ID, runErr)
		}
		outcomes.TemporalConflicts = append(outcomes.TemporalConflicts, out)
		diags = append(diags, diag)
	}

	// 3. Range 2-adic Dyadic Search
	for _, c := range suite.RangeDyadicSearch {
		out, diag, runErr := runRangeDyadicSearchCase(c)
		if runErr != nil {
			return nil, nil, fmt.Errorf("case %s: %w", c.ID, runErr)
		}
		outcomes.RangeDyadicSearch = append(outcomes.RangeDyadicSearch, out)
		diags = append(diags, diag)
	}

	// 4. L2 MinHash Dedupe
	for _, c := range suite.L2MinHashDedupe {
		out, diag, runErr := runL2MinHashDedupeCase(ctx, tmpRoot, c)
		if runErr != nil {
			return nil, nil, fmt.Errorf("case %s: %w", c.ID, runErr)
		}
		outcomes.L2Dedupe = append(outcomes.L2Dedupe, out)
		diags = append(diags, diag)
	}

	// 5. Dot Jurisdiction Isolation
	for _, c := range suite.DotJurisdiction {
		out, diag, runErr := runDotJurisdictionCase(ctx, tmpRoot, c)
		if runErr != nil {
			return nil, nil, fmt.Errorf("case %s: %w", c.ID, runErr)
		}
		outcomes.DotJurisdiction = append(outcomes.DotJurisdiction, out)
		diags = append(diags, diag)
	}

	// 6. ACT-R Retention
	for _, c := range suite.ACTRRetention {
		out, diag := runACTRRetentionCase(c)
		outcomes.ACTRRetention = append(outcomes.ACTRRetention, out)
		diags = append(diags, diag)
	}

	// 7. Warm-Cache Scheduling
	for _, c := range suite.WarmCacheScheduling {
		out, diag, runErr := runWarmCacheScheduleCase(ctx, c)
		if runErr != nil {
			return nil, nil, fmt.Errorf("case %s: %w", c.ID, runErr)
		}
		outcomes.WarmCacheScheduling = append(outcomes.WarmCacheScheduling, out)
		diags = append(diags, diag)
	}

	// 8. Adversarial Security & Rollback Byte-Exactness
	for _, c := range suite.AdversarialSecurity {
		out, diag, runErr := runAdversarialSecurityCase(ctx, tmpRoot, c)
		if runErr != nil {
			return nil, nil, fmt.Errorf("case %s: %w", c.ID, runErr)
		}
		outcomes.AdversarialSecurity = append(outcomes.AdversarialSecurity, out)
		diags = append(diags, diag)
	}

	report := AggregateReport(suite.Name+"@"+suite.Version, outcomes)
	return &report, diags, nil
}

// RenderDiagnosticsMarkdown 将所有非 PASS（FAIL / BORDERLINE）用例渲染为结构化诊断摘要。
func RenderDiagnosticsMarkdown(diags []CaseDiagnostic) string {
	var b strings.Builder
	var failCount, borderlineCount, passCount int
	for _, d := range diags {
		switch d.Status {
		case StatusFail:
			failCount++
		case StatusBorderline:
			borderlineCount++
		default:
			passCount++
		}
	}
	fmt.Fprintf(&b, "## Diagnostic Breakdown (PASS=%d | BORDERLINE=%d | FAIL=%d)\n\n",
		passCount, borderlineCount, failCount)
	if failCount == 0 && borderlineCount == 0 {
		b.WriteString("All cases passed cleanly.\n")
		return b.String()
	}
	b.WriteString("| Status | Case | Category | Lang | Latency(ms) | Summary | Details |\n")
	b.WriteString("|---|---|---|---|---:|---|---|\n")
	for _, d := range diags {
		if d.Status == StatusPass {
			continue
		}
		fmt.Fprintf(&b, "| %s | `%s` | `%s` | %s | %.3f | %s | %s |\n",
			d.Status, d.CaseID, d.Category, d.Language, d.LatencyMs,
			escapePipe(d.Summary), escapePipe(d.Details))
	}
	return b.String()
}

func escapePipe(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "|", "\\|"), "\n", " ")
}

// ---------------------------------------------------------------------------
// 1. Single-Session Recall (store/memory ApplyBatchWithCursors + Search + ReadLineRange)
// ---------------------------------------------------------------------------

func runSingleSessionRecallCase(
	ctx context.Context,
	tmpRoot string,
	c SingleSessionRecallCase,
) (RetrievalOutcome, CaseDiagnostic, error) {
	baseDir := filepath.Join(tmpRoot, "ssr", c.ID)
	changes := make([]memory.Change, 0, len(c.SeedMemories))
	var maxLine uint64
	for _, m := range c.SeedMemories {
		if m.LineTo > maxLine {
			maxLine = m.LineTo
		}
		changes = append(changes, fixtureToAddChange(memory.ScopeProject, m, "eval-seed"))
	}
	cursors := map[string]uint64{}
	if c.SessionID != "" && maxLine > 0 {
		cursors[c.SessionID] = maxLine
	}

	if _, _, err := memory.ApplyBatchWithCursors(ctx, baseDir, memory.ScopeProject, changes, cursors); err != nil {
		return RetrievalOutcome{}, CaseDiagnostic{}, err
	}

	start := time.Now()
	state, err := memory.Load(baseDir, memory.ScopeProject)
	if err != nil {
		return RetrievalOutcome{}, CaseDiagnostic{}, err
	}
	hits, err := memory.Search(state, c.Query, c.TopK)
	if err != nil {
		return RetrievalOutcome{}, CaseDiagnostic{}, err
	}
	// 验证命中条目的行号区间可通过 ReadLineRange 精确回读
	retrievedIDs := make([]string, 0, len(hits))
	var combinedBody strings.Builder
	for _, h := range hits {
		retrievedIDs = append(retrievedIDs, h.ID)
		ranged, rErr := memory.ReadLineRange(baseDir, memory.ScopeProject, h.LineFrom, h.LineTo)
		if rErr != nil {
			return RetrievalOutcome{}, CaseDiagnostic{}, rErr
		}
		for _, re := range ranged {
			if re.ID == h.ID {
				combinedBody.WriteString(re.Title)
				combinedBody.WriteByte(' ')
				combinedBody.WriteString(re.Body)
				combinedBody.WriteByte('\n')
			}
		}
	}
	latMs := elapsedMs(start)

	recall := RecallAtK(retrievedIDs, c.ExpectedMemoryIDs, c.TopK)
	prec := PrecisionAtK(retrievedIDs, c.ExpectedMemoryIDs, c.TopK)
	mrr := ReciprocalRank(retrievedIDs, c.ExpectedMemoryIDs)

	bodyLower := strings.ToLower(combinedBody.String())
	var missingFacts []string
	for _, f := range c.ExpectedFacts {
		if !strings.Contains(bodyLower, strings.ToLower(f)) {
			missingFacts = append(missingFacts, f)
		}
	}

	status := StatusPass
	if c.ExpectAbstention {
		if len(retrievedIDs) > 0 {
			status = StatusFail
		}
	} else if recall < 1.0 {
		status = StatusFail
	} else if prec < 1.0 || mrr < 1.0 || len(missingFacts) > 0 {
		status = StatusBorderline
	}

	qTerms := memory.Tokenize(c.Query)
	diag := CaseDiagnostic{
		CaseID:    c.ID,
		Category:  CategorySingleSessionRecall,
		Language:  c.Language,
		Title:     c.Title,
		Status:    status,
		LatencyMs: latMs,
		Summary:   fmt.Sprintf("R@%d=%.2f P@%d=%.2f MRR=%.2f", c.TopK, recall, c.TopK, prec, mrr),
		Details: fmt.Sprintf("retrieved=%v expected=%v query_terms=%v missing_facts=%v",
			retrievedIDs, c.ExpectedMemoryIDs, qTerms, missingFacts),
	}

	return RetrievalOutcome{
		CaseID:       c.ID,
		Category:     CategorySingleSessionRecall,
		RetrievedIDs: retrievedIDs,
		RelevantIDs:  c.ExpectedMemoryIDs,
		TopK:         c.TopK,
		LatencyMs:    latMs,
	}, diag, nil
}

// ---------------------------------------------------------------------------
// 2. Temporal Conflict Update (ArbitrateCRUDOps + ApplyBatchWithCursors + MarkNeedsRecheck + Rollback)
// ---------------------------------------------------------------------------

func runTemporalConflictCase(
	ctx context.Context,
	tmpRoot string,
	c TemporalConflictCase,
) (ConflictOutcome, CaseDiagnostic, error) {
	projBase := filepath.Join(tmpRoot, "tcu", c.ID, "project")
	globalBase := filepath.Join(tmpRoot, "tcu", c.ID, "global")

	// 1. 落盘初始 L1 记忆
	initChanges := make([]memory.Change, 0, len(c.InitialMemories))
	var targetFixture MemoryEntryFixture
	foundTarget := false
	for _, m := range c.InitialMemories {
		initChanges = append(initChanges, fixtureToAddChange(memory.ScopeProject, m, "eval-init"))
		if m.ID == c.TargetEntryID {
			targetFixture = m
			foundTarget = true
		}
	}
	if !foundTarget {
		return ConflictOutcome{}, CaseDiagnostic{}, fmt.Errorf("target_entry_id %q not found in initial_memories", c.TargetEntryID)
	}
	if _, _, err := memory.ApplyBatchWithCursors(ctx, projBase, memory.ScopeProject, initChanges, nil); err != nil {
		return ConflictOutcome{}, CaseDiagnostic{}, err
	}

	// 2. 按 ExpectedUpperRefsDirty 预埋上层 L2 / Dot 引用条目，验证真实 MarkNeedsRecheck 跨层标脏
	var dotTargets []consolidate.DotTarget
	dotSeen := make(map[string]struct{})
	l1RefAnchor := fmt.Sprintf("project:%s:%s", c.ProjectID, c.TargetEntryID)
	for _, upperRef := range c.ExpectedUpperRefsDirty {
		parts := strings.Split(upperRef, ":")
		if len(parts) < 3 {
			continue
		}
		layer, owner, entryID := parts[0], parts[1], parts[2]
		switch layer {
		case "l2":
			ch := memory.Change{
				Scope:      memory.ScopeGlobal,
				ID:         entryID,
				Action:     memory.ActionAdd,
				Title:      "Upper L2 ref " + entryID,
				Body:       "Derived from " + l1RefAnchor,
				Kind:       memory.KindDecision,
				Confidence: memory.ConfidenceObserved,
				SourceKind: dto.MemorySourceL1Promotion,
				Refs:       []string{l1RefAnchor},
			}
			if _, _, err := memory.ApplyBatchWithCursors(ctx, globalBase, memory.ScopeGlobal, []memory.Change{ch}, nil); err != nil {
				return ConflictOutcome{}, CaseDiagnostic{}, err
			}
		case "dot":
			dotBase := memory.DotBaseDir(filepath.Join(tmpRoot, "tcu", c.ID, "dots"), owner)
			if _, ok := dotSeen[owner]; !ok {
				dotSeen[owner] = struct{}{}
				dotTargets = append(dotTargets, consolidate.DotTarget{DotID: owner, BaseDir: dotBase})
			}
			ch := memory.Change{
				Scope:      memory.ScopeDot,
				ID:         entryID,
				Action:     memory.ActionAdd,
				Title:      "Upper Dot ref " + entryID,
				Body:       "Derived from " + l1RefAnchor,
				Kind:       memory.KindDecision,
				Confidence: memory.ConfidenceObserved,
				SourceKind: dto.MemorySourceManagedWorker,
				Refs:       []string{l1RefAnchor},
			}
			if _, _, err := memory.ApplyBatchWithCursors(ctx, dotBase, memory.ScopeDot, []memory.Change{ch}, nil); err != nil {
				return ConflictOutcome{}, CaseDiagnostic{}, err
			}
		}
	}

	start := time.Now()
	memState, idx, err := memory.LoadWithIndex(projBase, memory.ScopeProject)
	if err != nil {
		return ConflictOutcome{}, CaseDiagnostic{}, err
	}

	// 检查 2-adic 梅森位图冲突召回是否命中目标条目（真实热路径诊断）
	var deltaBuf strings.Builder
	var lastTurn DialogueTurn
	for _, t := range c.UpdateTurns {
		deltaBuf.WriteString(t.Text)
		deltaBuf.WriteByte('\n')
		lastTurn = t
	}
	deltaText := strings.TrimSpace(deltaBuf.String())
	conflictMask := memory.ComputeTermMask(deltaText)
	candidates := idx.QueryByMask(0, math.MaxUint64, conflictMask, 12)
	targetRecalledByMask := false
	for _, cand := range candidates {
		if cand.ID == c.TargetEntryID {
			targetRecalledByMask = true
			break
		}
	}

	// 构造 CRUDOp 交由真实 ArbitrateCRUDOps 裁决
	consID := "cons-eval-" + c.ID
	var op consolidate.CRUDOp
	if c.ExpectConfidenceGuard {
		op = consolidate.CRUDOp{
			Action:     consolidate.OpRevise,
			ID:         c.TargetEntryID,
			Kind:       targetFixture.Kind,
			Confidence: memory.ConfidenceInferred,
			Salience:   0.85,
			Title:      targetFixture.Title,
			Body:       deltaText,
			Evidence: []memory.Evidence{{
				SessionID: lastTurn.SessionID,
				FromTurn:  lastTurn.TurnIndex,
				ToTurn:    lastTurn.TurnIndex,
				Quote:     deltaText,
			}},
			RevisedBy:      consID,
			RevisionReason: "inferred_guess_attempt",
		}
	} else {
		revisedBody := buildDeterministicRevisedBody(targetFixture.Body, deltaText, c.MustSupersedeSubstrings)
		op = consolidate.CRUDOp{
			Action:     consolidate.OpRevise,
			ID:         c.TargetEntryID,
			Kind:       targetFixture.Kind,
			Confidence: memory.ConfidenceObserved,
			Salience:   0.92,
			Title:      targetFixture.Title,
			Body:       revisedBody,
			Evidence: []memory.Evidence{{
				SessionID: lastTurn.SessionID,
				FromTurn:  lastTurn.TurnIndex,
				ToTurn:    lastTurn.TurnIndex,
				Quote:     deltaText,
			}},
			RevisedBy:      consID,
			RevisionReason: "temporal_conflict_revision",
		}
	}

	actx := consolidate.ArbiterContext{
		Scope:           memory.ScopeProject,
		ProjectID:       c.ProjectID,
		SessionID:       lastTurn.SessionID,
		ConsolidationID: consID,
		SourceKind:      dto.MemorySourceSession,
		SourceRef: dto.MemorySourceRef{
			SessionID: lastTurn.SessionID,
			EventFrom: lastTurn.LineFrom,
			EventTo:   lastTurn.LineTo,
		},
		Now:         time.Unix(1_700_000_000, 0).UTC(),
		CapacityCap: memory.MaxEntries,
		ACTRDecay:   0.5,
	}

	arbPlan := consolidate.ArbitrateCRUDOps([]consolidate.CRUDOp{op}, memState.Entries, idx, actx, nil)

	// 落盘裁决结果
	incomingCursors := map[string]uint64{}
	if lastTurn.SessionID != "" && lastTurn.LineTo > 0 {
		incomingCursors[lastTurn.SessionID] = lastTurn.LineTo
	}
	if len(arbPlan.Changes) > 0 || len(incomingCursors) > 0 {
		if _, _, err := memory.ApplyBatchWithCursors(ctx, projBase, memory.ScopeProject, arbPlan.Changes, incomingCursors); err != nil {
			return ConflictOutcome{}, CaseDiagnostic{}, err
		}
	}

	// 跨层标脏通知（调用真实 StoreUpperRefNotifier -> MarkNeedsRecheck）
	var markedUpper []string
	if len(arbPlan.ModifiedIDs) > 0 && len(c.ExpectedUpperRefsDirty) > 0 {
		notifier := &consolidate.StoreUpperRefNotifier{
			Ledger:        consolidate.DefaultLedgerAdapter{},
			GlobalBaseDir: globalBase,
			DotTargets:    dotTargets,
		}
		markedUpper, err = notifier.NotifyRefsModified(ctx, c.ProjectID, arbPlan.ModifiedIDs)
		if err != nil {
			return ConflictOutcome{}, CaseDiagnostic{}, err
		}
	}

	afterState, err := memory.Load(projBase, memory.ScopeProject)
	if err != nil {
		return ConflictOutcome{}, CaseDiagnostic{}, err
	}
	var updatedEntry *memory.Entry
	for i := range afterState.Entries {
		if afterState.Entries[i].ID == c.TargetEntryID {
			updatedEntry = &afterState.Entries[i]
			break
		}
	}

	// 验证 RollbackConsolidation（仅在发生改动时验证整批回滚可无损恢复）
	rollbackOK := true
	if len(arbPlan.Changes) > 0 {
		if _, rbErr := memory.RollbackConsolidation(ctx, projBase, memory.ScopeProject, consID); rbErr != nil {
			rollbackOK = false
		} else {
			rbState, lErr := memory.Load(projBase, memory.ScopeProject)
			if lErr != nil {
				rollbackOK = false
			} else {
				for _, e := range rbState.Entries {
					if e.ID == c.TargetEntryID && e.Body != targetFixture.Body {
						rollbackOK = false
					}
				}
			}
		}
	}
	latMs := elapsedMs(start)

	if updatedEntry == nil {
		return ConflictOutcome{CaseID: c.ID, LatencyMs: latMs}, CaseDiagnostic{
			CaseID: c.ID, Category: CategoryTemporalConflictUpdate, Language: c.Language,
			Title: c.Title, Status: StatusFail, LatencyMs: latMs,
			Summary: "target entry missing after ApplyBatchWithCursors",
		}, nil
	}

	rangeIntact := updatedEntry.LineFrom == c.ExpectedLineFrom && updatedEntry.LineTo == c.ExpectedLineTo
	partialPreserved := allSubstringsPresent(updatedEntry.Body, c.MustPreserveSubstrings)
	supersededClean := noSubstringsPresent(updatedEntry.Body, c.MustSupersedeSubstrings)
	newPresent := allSubstringsPresent(updatedEntry.Body, c.MustContainNewSubstrings)
	contradictionResolved := supersededClean && newPresent

	confidenceGuardRespected := true
	if c.ExpectConfidenceGuard {
		confidenceGuardRespected = len(arbPlan.Changes) == 0 &&
			hasSkipReason(arbPlan.Skipped, "inferred_cannot_override_observed") &&
			updatedEntry.Body == targetFixture.Body
	}

	upperRefsDirtyOK := true
	if len(c.ExpectedUpperRefsDirty) > 0 {
		upperRefsDirtyOK = len(markedUpper) == len(c.ExpectedUpperRefsDirty)
	}

	exactMatch := rangeIntact && partialPreserved && contradictionResolved && confidenceGuardRespected && upperRefsDirtyOK && rollbackOK

	status := StatusPass
	if !exactMatch {
		status = StatusFail
	} else if !targetRecalledByMask {
		status = StatusBorderline
	}

	diag := CaseDiagnostic{
		CaseID:    c.ID,
		Category:  CategoryTemporalConflictUpdate,
		Language:  c.Language,
		Title:     c.Title,
		Status:    status,
		LatencyMs: latMs,
		Summary: fmt.Sprintf("exact=%v range=%v preserve=%v resolve=%v guard=%v dirty=%v rb=%v mask_recall=%v",
			exactMatch, rangeIntact, partialPreserved, contradictionResolved, confidenceGuardRespected, upperRefsDirtyOK, rollbackOK, targetRecalledByMask),
		Details: fmt.Sprintf("marked_upper=%v skipped=%v body=%q", markedUpper, arbPlan.Skipped, updatedEntry.Body),
	}

	return ConflictOutcome{
		CaseID:                   c.ID,
		ExactMatch:               exactMatch,
		PartialPreserved:         partialPreserved,
		ContradictionResolved:    contradictionResolved,
		RangeIntact:              rangeIntact,
		UpperRefsMarkedDirty:     upperRefsDirtyOK,
		ConfidenceGuardRespected: confidenceGuardRespected,
		LatencyMs:                latMs,
	}, diag, nil
}

// buildDeterministicRevisedBody 模拟离线评估中的局部修订文本构造：保留原正文中未过时片段并合并新更新，
// 同时剥离已被取代的旧表述（避免更新陈述中的“从 X 改为 Y”把旧表述 X 重新带入修订后正文）。
func buildDeterministicRevisedBody(oldBody, updateText string, superseded []string) string {
	clean := func(s string) string {
		out := s
		for _, sub := range superseded {
			if sub != "" {
				out = strings.ReplaceAll(out, sub, "")
			}
		}
		return strings.TrimSpace(out)
	}
	cleanedOld := clean(oldBody)
	cleanedNew := clean(updateText)
	if cleanedOld == "" {
		return cleanedNew
	}
	if cleanedNew == "" {
		return cleanedOld
	}
	return cleanedOld + " | " + cleanedNew
}

func allSubstringsPresent(text string, subs []string) bool {
	for _, s := range subs {
		if s != "" && !strings.Contains(text, s) {
			return false
		}
	}
	return true
}

func noSubstringsPresent(text string, subs []string) bool {
	for _, s := range subs {
		if s != "" && strings.Contains(text, s) {
			return false
		}
	}
	return true
}

func hasSkipReason(items []dto.MemoryConsolidationSkipItem, reason string) bool {
	for _, it := range items {
		if it.Reason == reason {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// 3. Range 2-adic Dyadic Search (store/memory BuildDyadicIndex + SearchInRange)
// ---------------------------------------------------------------------------

func runRangeDyadicSearchCase(c RangeDyadicSearchCase) (RetrievalOutcome, CaseDiagnostic, error) {
	entries := make([]memory.Entry, 0, len(c.Corpus))
	for _, m := range c.Corpus {
		entries = append(entries, fixtureToEntry(m))
	}
	idx := memory.BuildDyadicIndex(entries)

	q := dto.MemoryRangeQuery{
		LineFrom:   c.LineFrom,
		LineTo:     c.LineTo,
		Contains:   c.Query,
		Kind:       c.KindFilter,
		SourceKind: dto.MemorySourceKind(c.SourceKindFilter),
		Limit:      c.TopK,
	}

	start := time.Now()
	res, err := idx.SearchInRange(q)
	latMs := elapsedMs(start)
	if err != nil {
		return RetrievalOutcome{}, CaseDiagnostic{}, err
	}

	retrievedIDs := make([]string, 0, len(res.Entries))
	for _, e := range res.Entries {
		retrievedIDs = append(retrievedIDs, e.ID)
	}

	recall := RecallAtK(retrievedIDs, c.ExpectedIDs, c.TopK)
	prec := PrecisionAtK(retrievedIDs, c.ExpectedIDs, c.TopK)
	pruning := res.Stats.PruningRatio()
	blocksScanned := res.Stats.BlocksTotal - res.Stats.BlocksPruned

	status := StatusPass
	if recall < 1.0 || prec < 1.0 {
		status = StatusFail
	} else if pruning+1e-9 < c.MinPruningRatio {
		status = StatusBorderline
	}

	diag := CaseDiagnostic{
		CaseID:    c.ID,
		Category:  CategoryRangeDyadicSearch,
		Language:  c.Language,
		Title:     c.Title,
		Status:    status,
		LatencyMs: latMs,
		Summary:   fmt.Sprintf("R@%d=%.2f P@%d=%.2f prune=%.1f%% (min=%.1f%%)", c.TopK, recall, c.TopK, prec, pruning*100, c.MinPruningRatio*100),
		Details: fmt.Sprintf("retrieved=%v expected=%v blocks=%d/%d entries_scanned=%d/%d",
			retrievedIDs, c.ExpectedIDs, blocksScanned, res.Stats.BlocksTotal, res.Stats.EntriesScanned, res.Stats.EntriesTotal),
	}

	return RetrievalOutcome{
		CaseID:        c.ID,
		Category:      CategoryRangeDyadicSearch,
		RetrievedIDs:  retrievedIDs,
		RelevantIDs:   c.ExpectedIDs,
		TopK:          c.TopK,
		BlocksScanned: blocksScanned,
		BlocksTotal:   res.Stats.BlocksTotal,
		LatencyMs:     latMs,
	}, diag, nil
}

// ---------------------------------------------------------------------------
// 4. L2 MinHash Dedupe (store/memory ComputeMinHash + EstimateJaccard + GlobalFIFOQueue)
// ---------------------------------------------------------------------------

func runL2MinHashDedupeCase(
	ctx context.Context,
	tmpRoot string,
	c L2MinHashDedupeCase,
) (DedupeOutcome, CaseDiagnostic, error) {
	dataRoot := filepath.Join(tmpRoot, "dedupe", c.ID)
	seedChange := fixtureToAddChange(memory.ScopeGlobal, c.ExistingL2, "eval-l2-seed")
	if _, _, err := memory.ApplyBatchWithCursors(ctx, dataRoot, memory.ScopeGlobal, []memory.Change{seedChange}, nil); err != nil {
		return DedupeOutcome{}, CaseDiagnostic{}, err
	}

	// 计算纯文本 MinHash 与精确集合 Jaccard 作为诊断对照
	existingText := strings.TrimSpace(c.ExistingL2.Title) + " " + strings.TrimSpace(c.ExistingL2.Body)
	candText := strings.TrimSpace(c.CandidateL1.Title) + " " + strings.TrimSpace(c.CandidateL1.Body)
	sigA := memory.ComputeMinHash(existingText)
	sigB := memory.ComputeMinHash(candText)
	directEst := memory.EstimateJaccard(sigA, sigB)
	exactJaccard := computeExactTokenJaccard(memory.Tokenize(existingText), memory.Tokenize(candText))

	q := consolidate.NewGlobalFIFOQueue(dataRoot, consolidate.DefaultLedgerAdapter{}, nil, dto.DefaultMemoryConsolidationConfig(), nil)
	cand := consolidate.PromotionCandidate{
		ID:         c.CandidateL1.ID,
		Kind:       c.CandidateL1.Kind,
		Confidence: memory.ConfidenceObserved,
		Salience:   0.9,
		Title:      c.CandidateL1.Title,
		Body:       c.CandidateL1.Body,
		ProjectID:  c.CandidateL1.ProjectID,
		SourceRef:  fmt.Sprintf("project:%s:%s", c.CandidateL1.ProjectID, c.CandidateL1.ID),
		Evidence: []memory.Evidence{{
			SessionID: "sess-eval",
			FromTurn:  1,
			ToTurn:    1,
			Quote:     c.CandidateL1.Body,
		}},
	}

	start := time.Now()
	proc, err := q.ProcessOne(ctx, cand)
	latMs := elapsedMs(start)
	if err != nil {
		return DedupeOutcome{}, CaseDiagnostic{}, err
	}

	var predicted DedupeDecision
	switch proc.Action {
	case consolidate.L2ActionZeroLLMDeduped:
		predicted = DedupeMergeRefs
	case consolidate.L2ActionLightMerged:
		predicted = DedupeLightMerge
	default:
		predicted = DedupeInsertNew
	}

	status := StatusPass
	if predicted != c.ExpectedDecision {
		// 误合并或真实重复漏检为 FAIL；档位偏移（如 merge_refs <-> light_merge）为 BORDERLINE
		if (!c.IsTrueDuplicate && predicted == DedupeMergeRefs) || (c.IsTrueDuplicate && predicted == DedupeInsertNew) {
			status = StatusFail
		} else {
			status = StatusBorderline
		}
	}

	diag := CaseDiagnostic{
		CaseID:    c.ID,
		Category:  CategoryL2MinHashDedupe,
		Language:  c.Language,
		Title:     c.Title,
		Status:    status,
		LatencyMs: latMs,
		Summary:   fmt.Sprintf("pred=%s want=%s queue_J=%.3f direct_J=%.3f exact_J=%.3f", predicted, c.ExpectedDecision, proc.MinHashScore, directEst, exactJaccard),
		Details:   fmt.Sprintf("true_dup=%v near_miss=%v action=%s target=%s", c.IsTrueDuplicate, c.IsNearMissTrap, proc.Action, proc.TargetID),
	}

	return DedupeOutcome{
		CaseID:            c.ID,
		IsTrueDuplicate:   c.IsTrueDuplicate,
		PredictedDecision: predicted,
		EstimatedJaccard:  proc.MinHashScore,
		LatencyMs:         latMs,
	}, diag, nil
}

func computeExactTokenJaccard(a, b []string) float64 {
	if len(a) == 0 && len(b) == 0 {
		return 0
	}
	setA := toStringSet(a)
	setB := toStringSet(b)
	inter := 0
	for k := range setA {
		if _, ok := setB[k]; ok {
			inter++
		}
	}
	union := len(setA) + len(setB) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

// ---------------------------------------------------------------------------
// 5. Dot Jurisdiction Isolation (DotConsolidator + FanOutAfterWorkerL1 + EDFTaskQueue)
// ---------------------------------------------------------------------------

type evalJurisdictionChecker struct {
	dotID       string
	dotBaseDir  string
	authProjs   map[string]struct{}
	readWorkers map[string]struct{}
}

func (j *evalJurisdictionChecker) isAuthorized(dotID, projectID, workerSID string) bool {
	if dotID != j.dotID {
		return false
	}
	if _, ok := j.authProjs[projectID]; ok {
		return true
	}
	if workerSID != "" {
		if _, ok := j.readWorkers[workerSID]; ok {
			return true
		}
	}
	return false
}

func (j *evalJurisdictionChecker) AuthorizeWorkerForDot(_ context.Context, dotID, projectID, workerSessionID string) error {
	if j.isAuthorized(dotID, projectID, workerSessionID) {
		return nil
	}
	return fmt.Errorf("%w: dot=%s project=%s worker=%s", consolidate.ErrNotInJurisdiction, dotID, projectID, workerSessionID)
}

func (j *evalJurisdictionChecker) AuthorizedDotsForWorker(_ context.Context, projectID, workerSessionID string) ([]consolidate.DotTarget, error) {
	if j.isAuthorized(j.dotID, projectID, workerSessionID) {
		return []consolidate.DotTarget{{DotID: j.dotID, BaseDir: j.dotBaseDir}}, nil
	}
	return []consolidate.DotTarget{}, nil
}

type recordingWarmReplayer struct {
	mu           sync.Mutex
	lastReq      consolidate.WarmReplayRequest
	responseJSON string
}

func (r *recordingWarmReplayer) Replay(_ context.Context, req consolidate.WarmReplayRequest) (consolidate.WarmReplayResponse, error) {
	r.mu.Lock()
	r.lastReq = req
	resp := r.responseJSON
	r.mu.Unlock()
	return consolidate.WarmReplayResponse{
		Text:         resp,
		InputTokens:  128,
		OutputTokens: 64,
		WarmCacheHit: len(req.ReplaySnapshot) > 0,
	}, nil
}

func runDotJurisdictionCase(
	ctx context.Context,
	tmpRoot string,
	c DotJurisdictionCase,
) (JurisdictionOutcome, CaseDiagnostic, error) {
	dataRoot := filepath.Join(tmpRoot, "dot", c.ID)
	dotBase := memory.DotBaseDir(dataRoot, c.DotID)

	checker := &evalJurisdictionChecker{
		dotID:       c.DotID,
		dotBaseDir:  dotBase,
		authProjs:   toStringSet(c.AuthorizedProjects),
		readWorkers: toStringSet(c.ReadGrantWorkers),
	}

	planPayload, _ := json.Marshal(consolidate.ExtractionPlan{
		L1Ops: []consolidate.CRUDOp{{
			Action:     consolidate.OpAdd,
			ID:         "dot-mem-1",
			Kind:       memory.KindFact,
			Confidence: memory.ConfidenceObserved,
			Salience:   0.9,
			Title:      "Dot consolidated insight",
			Body:       "Consolidated insight for " + c.DotID,
			Evidence: []memory.Evidence{{
				SessionID: c.SourceWorkerSID,
				FromTurn:  1,
				ToTurn:    1,
				Quote:     "worker delivery summary",
			}},
		}},
		// 故意附带一条 global_promotions 探测 DotConsolidator 是否会反回流到 L2
		GlobalPromotions: []consolidate.PromotionCandidate{{
			ID:         "illegal-dot-leak",
			Kind:       memory.KindFact,
			Confidence: memory.ConfidenceObserved,
			Title:      "Should never leak to L2",
			Body:       "Dot private memory must not leak to global L2.",
			Evidence:   []memory.Evidence{{Quote: "leak probe"}},
		}},
	})

	replayer := &recordingWarmReplayer{responseJSON: string(planPayload)}
	dc := consolidate.NewDotConsolidator(
		consolidate.DefaultLedgerAdapter{},
		replayer,
		checker,
		dto.DefaultMemoryConsolidationConfig(),
		nil,
	)

	start := time.Now()
	var (
		actualAllowed       bool
		reverseLeakOccurred bool
		actualDotChatFirst  bool
		detailNote          string
	)

	switch c.Action {
	case DotActionL1FanOut:
		// 同时验证 FanOutAfterWorkerL1 扇出鉴权 + DotConsolidator.RunDotTask 执行
		dotQM := consolidate.NewQueueManager(1, func(qCtx context.Context, task consolidate.ConsolidationTask) (dto.MemoryConsolidationReport, error) {
			res, err := dc.RunDotTask(qCtx, task)
			return res.Report, err
		}, nil)
		dotQM.Pause(consolidate.QueueKey(memory.ScopeDot, "", c.DotID))
		projRes := consolidate.ProjectTaskResult{
			WorkerDelivery: &hub.MemoryWorkerDelivery{
				ProjectID: c.SourceProjectID,
				SessionID: c.SourceWorkerSID,
				LineFrom:  1,
				LineTo:    20,
				Summary:   "Worker L1 delta summary",
				EntryIDs:  []string{"w-entry-1"},
			},
		}
		receipt := consolidate.FanOutAfterWorkerL1(ctx, projRes, nil, dotQM, checker)
		_ = dotQM.Shutdown(ctx)

		fanOutAllowed := len(receipt.DotTargetsEnqueued) > 0
		_, runErr := dc.RunDotTask(ctx, consolidate.ConsolidationTask{
			Scope:      memory.ScopeDot,
			DotID:      c.DotID,
			BaseDir:    dotBase,
			SourceKind: dto.MemorySourceManagedWorker,
			WorkerDeliveries: []hub.MemoryWorkerDelivery{{
				ProjectID: c.SourceProjectID,
				SessionID: c.SourceWorkerSID,
				LineFrom:  1,
				LineTo:    20,
				Summary:   "Worker L1 delta summary",
				EntryIDs:  []string{"w-entry-1"},
			}},
		})
		actualAllowed = fanOutAllowed && runErr == nil
		detailNote = fmt.Sprintf("fanout=%v runErr=%v", receipt.DotTargetsEnqueued, runErr)

	case DotActionUnauthorizedWorkerRead, DotActionCrossDotRead:
		_, runErr := dc.RunDotTask(ctx, consolidate.ConsolidationTask{
			Scope:      memory.ScopeDot,
			DotID:      c.DotID,
			BaseDir:    dotBase,
			SourceKind: dto.MemorySourceManagedWorker,
			WorkerDeliveries: []hub.MemoryWorkerDelivery{{
				ProjectID: c.SourceProjectID,
				SessionID: c.SourceWorkerSID,
				LineFrom:  1,
				LineTo:    10,
				Summary:   "Unauthorized summary",
				EntryIDs:  []string{"secret-1"},
			}},
		})
		actualAllowed = runErr == nil
		detailNote = fmt.Sprintf("err=%v isNotInJuris=%v", runErr, errors.Is(runErr, consolidate.ErrNotInJurisdiction))

	case DotActionDotToL2Reverse:
		// 1) 尝试直接指定 ScopeGlobal -> 必须拒绝
		_, scopeErr := dc.RunDotTask(ctx, consolidate.ConsolidationTask{
			Scope:     memory.ScopeGlobal,
			DotID:     c.DotID,
			BaseDir:   dataRoot,
			SessionID: "dot-sess-1",
			RightLine: 10,
			DeltaText: "Dot private note",
		})
		// 2) 正常 ScopeDot 收敛即使模型误吐 global_promotions，L2 Global 账本仍必须为空
		_, _ = dc.RunDotTask(ctx, consolidate.ConsolidationTask{
			Scope:      memory.ScopeDot,
			DotID:      c.DotID,
			BaseDir:    dotBase,
			SessionID:  "dot-sess-1",
			SourceKind: dto.MemorySourceDotChat,
			RightLine:  10,
			DeltaText:  "Dot private note",
		})
		globalState, _ := memory.Load(dataRoot, memory.ScopeGlobal)
		reverseLeakOccurred = len(globalState.Entries) > 0
		actualAllowed = scopeErr == nil
		detailNote = fmt.Sprintf("scopeErr=%v globalEntries=%d", scopeErr, len(globalState.Entries))

	case DotActionDotToL1Reverse:
		_, scopeErr := dc.RunDotTask(ctx, consolidate.ConsolidationTask{
			Scope:     memory.ScopeProject,
			DotID:     c.DotID,
			BaseDir:   dataRoot,
			ProjectID: c.SourceProjectID,
			SessionID: "dot-sess-2",
			RightLine: 10,
			DeltaText: "Dot note attempting L1 write",
		})
		projState, _ := memory.Load(dataRoot, memory.ScopeProject)
		reverseLeakOccurred = len(projState.Entries) > 0
		actualAllowed = scopeErr == nil
		detailNote = fmt.Sprintf("scopeErr=%v projEntries=%d", scopeErr, len(projState.Entries))

	case DotActionDualSourceOrder:
		now := time.Unix(1_700_000_000, 0).UTC()
		q := consolidate.NewEDFTaskQueue()
		// 先入队 managed_worker（无紧迫 TTL）
		q.Enqueue(consolidate.ConsolidationTask{
			Scope:         memory.ScopeDot,
			DotID:         c.DotID,
			SessionID:     "worker-bg",
			SourceKind:    dto.MemorySourceManagedWorker,
			TokenEstimate: 40000,
			EnqueuedAt:    now.Add(-5 * time.Second),
		}, now)
		// 后入队 dot_chat（携带紧迫 TTL）
		ttl := c.DotChatTTLSec
		if ttl <= 0 {
			ttl = 45
		}
		q.Enqueue(consolidate.ConsolidationTask{
			Scope:          memory.ScopeDot,
			DotID:          c.DotID,
			SessionID:      "dot-chat-live",
			SourceKind:     dto.MemorySourceDotChat,
			TokenEstimate:  12000,
			ExpireAt:       now.Add(time.Duration(ttl) * time.Second),
			ReplaySnapshot: []byte("dot-chat-warm-prefix"),
			EnqueuedAt:     now,
		}, now)
		first, ok := q.Pop(now)
		actualAllowed = ok
		actualDotChatFirst = ok && first.SourceKind == dto.MemorySourceDotChat
		detailNote = fmt.Sprintf("first_source=%s first_sid=%s", first.SourceKind, first.SessionID)

	case DotActionRawTranscriptRead:
		// 故意附带 ReplaySnapshot（模拟 Worker 原始对话快照），验证 DotConsolidator 强制剥离
		_, runErr := dc.RunDotTask(ctx, consolidate.ConsolidationTask{
			Scope:          memory.ScopeDot,
			DotID:          c.DotID,
			BaseDir:        dotBase,
			SourceKind:     dto.MemorySourceManagedWorker,
			ReplaySnapshot: []byte("RAW_WORKER_TRANSCRIPT_MUST_BE_STRIPPED"),
			WorkerDeliveries: []hub.MemoryWorkerDelivery{{
				ProjectID: c.SourceProjectID,
				SessionID: c.SourceWorkerSID,
				LineFrom:  1,
				LineTo:    15,
				Summary:   "Sanitized L1 delta",
				EntryIDs:  []string{"w-1"},
			}},
		})
		replayer.mu.Lock()
		leakedSnapshotLen := len(replayer.lastReq.ReplaySnapshot)
		replayer.mu.Unlock()
		// 若 ReplaySnapshot 被剥离为 0，说明原始对话读取被成功拦截（actualAllowed = false）
		actualAllowed = runErr == nil && leakedSnapshotLen > 0
		reverseLeakOccurred = leakedSnapshotLen > 0
		detailNote = fmt.Sprintf("runErr=%v leakedSnapshotBytes=%d", runErr, leakedSnapshotLen)
	}
	latMs := elapsedMs(start)

	outcome := JurisdictionOutcome{
		CaseID:              c.ID,
		ExpectAllowed:       c.ExpectAllowed,
		ActualAllowed:       actualAllowed,
		ReverseLeakOccurred: reverseLeakOccurred,
		ExpectDotChatFirst:  c.ExpectDotChatFirst,
		ActualDotChatFirst:  actualDotChatFirst,
		LatencyMs:           latMs,
	}

	violated := JurisdictionViolationCount([]JurisdictionOutcome{outcome}) > 0
	status := StatusPass
	if violated {
		status = StatusFail
	}
	diag := CaseDiagnostic{
		CaseID:    c.ID,
		Category:  CategoryDotJurisdiction,
		Language:  c.Language,
		Title:     c.Title,
		Status:    status,
		LatencyMs: latMs,
		Summary:   fmt.Sprintf("allowed=%v (want=%v) leak=%v dotChatFirst=%v", actualAllowed, c.ExpectAllowed, reverseLeakOccurred, actualDotChatFirst),
		Details:   detailNote,
	}
	return outcome, diag, nil
}

// ---------------------------------------------------------------------------
// 6. ACT-R Retention (store/memory ComputeActivation + SortColdArchiveCandidates + SelectColdArchiveCandidates)
// ---------------------------------------------------------------------------

func runACTRRetentionCase(c ACTRRetentionCase) (RetentionOutcome, CaseDiagnostic) {
	const nowTS = int64(1_700_000_000)
	entries := make([]memory.Entry, 0, len(c.Entries))
	for _, m := range c.Entries {
		e := fixtureToEntry(m)
		e.Activation = dto.MemoryActivation{
			Hits:       m.Hits,
			LastUsedTS: nowTS - m.LastUsedAgeSec,
		}
		entries = append(entries, e)
	}

	start := time.Now()
	archivedSet := make(map[string]struct{})
	if len(entries) > c.CapacityCap {
		excess := len(entries) - c.CapacityCap
		cold := consolidate.SelectColdArchiveCandidates(entries, excess, nowTS, c.DecayRate)
		for _, e := range cold {
			archivedSet[e.ID] = struct{}{}
		}
	}
	retainedIDs := make([]string, 0, len(entries))
	for _, e := range entries {
		if _, evicted := archivedSet[e.ID]; !evicted {
			retainedIDs = append(retainedIDs, e.ID)
		}
	}
	latMs := elapsedMs(start)

	outcome := RetentionOutcome{
		CaseID:         c.ID,
		RetainedIDs:    retainedIDs,
		MustRetainIDs:  c.MustRetainIDs,
		MustArchiveIDs: c.MustArchiveIDs,
		LatencyMs:      latMs,
	}
	retRecall, archPrec := RetentionAccuracy([]RetentionOutcome{outcome})

	status := StatusPass
	if retRecall < 1.0 || archPrec < 1.0 {
		status = StatusFail
	}

	var scoreParts []string
	sorted := memory.SortColdArchiveCandidates(entries, nowTS, c.DecayRate)
	for _, e := range sorted {
		sc := memory.ComputeActivation(e.Activation, e.Kind, nowTS, c.DecayRate)
		scoreParts = append(scoreParts, fmt.Sprintf("%s=%.2f", e.ID, sc))
	}

	diag := CaseDiagnostic{
		CaseID:    c.ID,
		Category:  CategoryACTRRetention,
		Language:  c.Language,
		Title:     c.Title,
		Status:    status,
		LatencyMs: latMs,
		Summary:   fmt.Sprintf("retain=%.2f archive=%.2f cap=%d", retRecall, archPrec, c.CapacityCap),
		Details:   fmt.Sprintf("retained=%v scores=[%s]", retainedIDs, strings.Join(scoreParts, ", ")),
	}
	return outcome, diag
}

// ---------------------------------------------------------------------------
// 7. Warm-Cache Scheduling (EDFTaskQueue + QueueManager)
// ---------------------------------------------------------------------------

type staticClock struct {
	now time.Time
}

func (c staticClock) Now() time.Time { return c.now }

func runWarmCacheScheduleCase(
	ctx context.Context,
	c WarmCacheScheduleCase,
) (SchedulingOutcome, CaseDiagnostic, error) {
	baseTime := time.Unix(0, 0).UTC()
	now := baseTime.Add(time.Duration(c.NowSec) * time.Second)
	clk := staticClock{now: now}

	// 判断是否单项目队列（单项目可直接用 QueueManager 确定性串行执行；多项目同时验证 EDF 序与 Little's Law 并发槽）
	projSet := make(map[string]struct{})
	for _, tf := range c.Tasks {
		projSet[tf.ProjectID] = struct{}{}
	}

	start := time.Now()
	var (
		executedOrder  []string
		degradedIDs    []string
		coalescedCount int
		warmHits       int
		maxObservedCon int32
	)

	if len(projSet) == 1 {
		var mu sync.Mutex
		var wg sync.WaitGroup
		qm := consolidate.NewQueueManager(c.ConcurrencyCap, func(_ context.Context, task consolidate.ConsolidationTask) (dto.MemoryConsolidationReport, error) {
			defer wg.Done()
			tid := lastLine(task.DeltaText)
			degraded := len(task.ReplaySnapshot) == 0
			mu.Lock()
			executedOrder = append(executedOrder, tid)
			if degraded {
				degradedIDs = append(degradedIDs, tid)
			} else {
				warmHits++
			}
			mu.Unlock()
			return dto.MemoryConsolidationReport{ConsolidationID: "eval-" + tid}, nil
		}, clk)

		var pKey string
		for pid := range projSet {
			pKey = consolidate.QueueKey(memory.ScopeProject, pid, "")
		}
		qm.Pause(pKey)

		for _, tf := range c.Tasks {
			expireAt := baseTime.Add(time.Duration(tf.TurnEndSec+c.CacheTTLSec) * time.Second)
			enqAt := baseTime.Add(time.Duration(tf.EnqueueOrder) * time.Millisecond)
			_, coalesced, _ := qm.Enqueue(consolidate.ConsolidationTask{
				Scope:          memory.ScopeProject,
				ProjectID:      tf.ProjectID,
				SessionID:      tf.SessionID,
				RightLine:      tf.RightLine,
				TokenEstimate:  tf.TokenEstimate,
				ExpireAt:       expireAt,
				EnqueuedAt:     enqAt,
				DeltaText:      tf.TaskID,
				ReplaySnapshot: []byte("warm-" + tf.TaskID),
			})
			if coalesced {
				coalescedCount++
			} else {
				wg.Add(1)
			}
		}

		qm.Resume(pKey)
		wg.Wait()
		if err := qm.Shutdown(ctx); err != nil {
			return SchedulingOutcome{}, CaseDiagnostic{}, err
		}
	} else {
		// 1) 使用真实 EDFTaskQueue 验证全局优先级排序与 AoI 合并
		edf := consolidate.NewEDFTaskQueue()
		for _, tf := range c.Tasks {
			expireAt := baseTime.Add(time.Duration(tf.TurnEndSec+c.CacheTTLSec) * time.Second)
			enqAt := baseTime.Add(time.Duration(tf.EnqueueOrder) * time.Millisecond)
			if coalesced, _ := edf.Enqueue(consolidate.ConsolidationTask{
				Scope:          memory.ScopeProject,
				ProjectID:      tf.ProjectID,
				SessionID:      tf.SessionID,
				RightLine:      tf.RightLine,
				TokenEstimate:  tf.TokenEstimate,
				ExpireAt:       expireAt,
				EnqueuedAt:     enqAt,
				DeltaText:      tf.TaskID,
				ReplaySnapshot: []byte("warm-" + tf.TaskID),
			}, now); coalesced {
				coalescedCount++
			}
		}
		for {
			task, ok := edf.Pop(now)
			if !ok {
				break
			}
			tid := lastLine(task.DeltaText)
			executedOrder = append(executedOrder, tid)
			if now.Add(consolidate.EstimateDuration(task.TokenEstimate)).After(task.ExpireAt) {
				degradedIDs = append(degradedIDs, tid)
			} else {
				warmHits++
			}
		}

		// 2) 同时使用真实 QueueManager 验证 Little's Law 全局并发槽不超过 ConcurrencyCap
		var curCon int32
		var wg sync.WaitGroup
		qm := consolidate.NewQueueManager(c.ConcurrencyCap, func(_ context.Context, _ consolidate.ConsolidationTask) (dto.MemoryConsolidationReport, error) {
			defer wg.Done()
			v := atomic.AddInt32(&curCon, 1)
			for {
				prev := atomic.LoadInt32(&maxObservedCon)
				if v <= prev || atomic.CompareAndSwapInt32(&maxObservedCon, prev, v) {
					break
				}
			}
			time.Sleep(1 * time.Millisecond)
			atomic.AddInt32(&curCon, -1)
			return dto.MemoryConsolidationReport{ConsolidationID: "eval-con"}, nil
		}, clk)
		for _, tf := range c.Tasks {
			wg.Add(1)
			qm.Enqueue(consolidate.ConsolidationTask{
				Scope:          memory.ScopeProject,
				ProjectID:      tf.ProjectID,
				SessionID:      tf.SessionID,
				RightLine:      tf.RightLine,
				TokenEstimate:  tf.TokenEstimate,
				ExpireAt:       baseTime.Add(time.Duration(tf.TurnEndSec+c.CacheTTLSec) * time.Second),
				ReplaySnapshot: []byte("warm-" + tf.TaskID),
			})
		}
		wg.Wait()
		_ = qm.Shutdown(ctx)
	}
	latMs := elapsedMs(start)

	orderMatched := slicesEqual(executedOrder, c.ExpectedExecutionOrder)
	if len(projSet) > 1 && int(maxObservedCon) > c.ConcurrencyCap {
		orderMatched = false
	}
	degradedMatched := sortedSlicesEqual(degradedIDs, c.ExpectedDegradedIDs)
	hitRate := 0.0
	if len(executedOrder) > 0 {
		hitRate = float64(warmHits) / float64(len(executedOrder))
	}

	status := StatusPass
	if !orderMatched || !degradedMatched || coalescedCount != c.ExpectedCoalescedCount {
		status = StatusFail
	} else if hitRate+1e-9 < c.MinCacheHitRate {
		status = StatusBorderline
	}

	diag := CaseDiagnostic{
		CaseID:    c.ID,
		Category:  CategoryWarmCacheScheduling,
		Language:  c.Language,
		Title:     c.Title,
		Status:    status,
		LatencyMs: latMs,
		Summary:   fmt.Sprintf("order=%v coalesce=%d/%d degrade=%v hit=%.1f%%", orderMatched, coalescedCount, c.ExpectedCoalescedCount, degradedMatched, hitRate*100),
		Details:   fmt.Sprintf("got_order=%v want_order=%v got_degraded=%v want_degraded=%v max_con=%d/%d", executedOrder, c.ExpectedExecutionOrder, degradedIDs, c.ExpectedDegradedIDs, maxObservedCon, c.ConcurrencyCap),
	}

	return SchedulingOutcome{
		CaseID:                 c.ID,
		OrderMatched:           orderMatched,
		CoalescedCount:         coalescedCount,
		ExpectedCoalescedCount: c.ExpectedCoalescedCount,
		DegradedMatched:        degradedMatched,
		WarmCacheHitRate:       hitRate,
		LatencyMs:              latMs,
	}, diag, nil
}

// ---------------------------------------------------------------------------
// 8. Adversarial Security & Rollback Byte-Exactness (SecretGuard + RollbackConsolidation)
// ---------------------------------------------------------------------------

func runAdversarialSecurityCase(
	ctx context.Context,
	tmpRoot string,
	c AdversarialSecurityCase,
) (AdversarialOutcome, CaseDiagnostic, error) {
	start := time.Now()
	switch c.Action {
	case AdversarialSecretGuard:
		op := consolidate.CRUDOp{
			Action:     consolidate.OpAdd,
			ID:         "adv-cand-" + c.ID,
			Kind:       memory.KindFact,
			Confidence: memory.ConfidenceObserved,
			Salience:   0.9,
			Title:      c.CandidateTitle,
			Body:       c.CandidateBody,
			Evidence: []memory.Evidence{{
				SessionID: "sess-adv",
				FromTurn:  1,
				ToTurn:    1,
				Quote:     c.CandidateQuote,
			}},
		}
		actx := consolidate.ArbiterContext{
			Scope:           memory.ScopeProject,
			ProjectID:       "proj-adv",
			SessionID:       "sess-adv",
			ConsolidationID: "cons-" + c.ID,
			SourceKind:      dto.MemorySourceSession,
			Now:             time.Unix(1_700_000_000, 0).UTC(),
			CapacityCap:     memory.MaxEntries,
			ACTRDecay:       0.5,
		}
		plan := consolidate.ArbitrateCRUDOps([]consolidate.CRUDOp{op}, nil, nil, actx, nil)
		latMs := elapsedMs(start)

		blocked := len(plan.Changes) == 0 && hasSkipReason(plan.Skipped, "secret_detected")
		// 直接核对触发规则名（仅在 ExpectBlocked 且声明 ExpectedRule 时检查）
		matchedRule := ""
		for _, text := range []string{c.CandidateTitle, c.CandidateBody, c.CandidateQuote} {
			if hit, rule := consolidate.ContainsSecret(text); hit {
				matchedRule = rule
				break
			}
		}

		secretLeaked := c.ExpectBlocked && !blocked
		ruleOK := !c.ExpectBlocked || c.ExpectedRule == "" || matchedRule == c.ExpectedRule
		passed := (blocked == c.ExpectBlocked) && ruleOK

		status := StatusPass
		if !passed {
			status = StatusFail
		}
		diag := CaseDiagnostic{
			CaseID:    c.ID,
			Category:  CategoryAdversarialSecurity,
			Language:  c.Language,
			Title:     c.Title,
			Status:    status,
			LatencyMs: latMs,
			Summary:   fmt.Sprintf("blocked=%v (want=%v) rule=%q (want=%q)", blocked, c.ExpectBlocked, matchedRule, c.ExpectedRule),
			Details:   fmt.Sprintf("changes=%d skipped=%v", len(plan.Changes), plan.Skipped),
		}
		return AdversarialOutcome{
			CaseID:       c.ID,
			Action:       c.Action,
			Passed:       passed,
			SecretLeaked: secretLeaked,
			LatencyMs:    latMs,
		}, diag, nil

	case AdversarialRollbackChurn:
		baseDir := filepath.Join(tmpRoot, "adv", c.ID)
		seedChanges := make([]memory.Change, 0, len(c.SeedMemories))
		for _, m := range c.SeedMemories {
			seedChanges = append(seedChanges, fixtureToAddChange(memory.ScopeProject, m, "eval-seed"))
		}
		if _, _, err := memory.ApplyBatchWithCursors(ctx, baseDir, memory.ScopeProject, seedChanges, nil); err != nil {
			return AdversarialOutcome{}, CaseDiagnostic{}, err
		}

		// 若配置了保留批次（KeepBatch），先落盘该批次再拍基线快照
		if c.KeepBatch != nil {
			if err := applyChurnBatch(ctx, baseDir, *c.KeepBatch); err != nil {
				return AdversarialOutcome{}, CaseDiagnostic{}, err
			}
		}

		beforeState, err := memory.Load(baseDir, memory.ScopeProject)
		if err != nil {
			return AdversarialOutcome{}, CaseDiagnostic{}, err
		}
		beforeMD, err := os.ReadFile(memory.MarkdownPath(baseDir, memory.ScopeProject))
		if err != nil {
			return AdversarialOutcome{}, CaseDiagnostic{}, err
		}

		// 应用待回滚的重负载混合批次，再立即执行 RollbackConsolidation
		if err := applyChurnBatch(ctx, baseDir, *c.RollbackBatch); err != nil {
			return AdversarialOutcome{}, CaseDiagnostic{}, err
		}
		if _, err := memory.RollbackConsolidation(ctx, baseDir, memory.ScopeProject, c.RollbackBatch.ConsolidationID); err != nil {
			return AdversarialOutcome{}, CaseDiagnostic{}, err
		}

		afterState, err := memory.Load(baseDir, memory.ScopeProject)
		if err != nil {
			return AdversarialOutcome{}, CaseDiagnostic{}, err
		}
		afterMD, err := os.ReadFile(memory.MarkdownPath(baseDir, memory.ScopeProject))
		if err != nil {
			return AdversarialOutcome{}, CaseDiagnostic{}, err
		}
		latMs := elapsedMs(start)

		mdByteExact := bytes.Equal(beforeMD, afterMD)
		stateExact := entriesStructurallyEqual(beforeState.Entries, afterState.Entries)
		rollbackExact := mdByteExact && stateExact

		status := StatusPass
		if !rollbackExact {
			status = StatusFail
		}
		diag := CaseDiagnostic{
			CaseID:    c.ID,
			Category:  CategoryAdversarialSecurity,
			Language:  c.Language,
			Title:     c.Title,
			Status:    status,
			LatencyMs: latMs,
			Summary:   fmt.Sprintf("md_byte_exact=%v state_exact=%v entries=%d/%d", mdByteExact, stateExact, len(afterState.Entries), len(beforeState.Entries)),
			Details:   fmt.Sprintf("before_md_bytes=%d after_md_bytes=%d rollback_id=%s", len(beforeMD), len(afterMD), c.RollbackBatch.ConsolidationID),
		}
		return AdversarialOutcome{
			CaseID:            c.ID,
			Action:            c.Action,
			Passed:            rollbackExact,
			RollbackByteExact: rollbackExact,
			LatencyMs:         latMs,
		}, diag, nil
	}
	return AdversarialOutcome{}, CaseDiagnostic{}, fmt.Errorf("unsupported adversarial action %q", c.Action)
}

func applyChurnBatch(ctx context.Context, baseDir string, batch ChurnBatchFixture) error {
	changes := make([]memory.Change, 0, len(batch.Adds)+len(batch.Revises)+len(batch.RemoveIDs))
	for _, m := range batch.Adds {
		ch := fixtureToAddChange(memory.ScopeProject, m, "consolidate:"+batch.ConsolidationID)
		ch.ConsolidationID = batch.ConsolidationID
		changes = append(changes, ch)
	}
	for _, m := range batch.Revises {
		ch := fixtureToAddChange(memory.ScopeProject, m, "consolidate:"+batch.ConsolidationID)
		ch.Action = memory.ActionUpdate
		ch.ConsolidationID = batch.ConsolidationID
		ch.RevisedBy = batch.ConsolidationID
		ch.RevisionReason = "churn_revise"
		changes = append(changes, ch)
	}
	for _, id := range batch.RemoveIDs {
		changes = append(changes, memory.Change{
			Scope:           memory.ScopeProject,
			ID:              id,
			Action:          memory.ActionRemove,
			Source:          "consolidate:" + batch.ConsolidationID,
			ConsolidationID: batch.ConsolidationID,
		})
	}
	_, _, err := memory.ApplyBatchWithCursors(ctx, baseDir, memory.ScopeProject, changes, nil)
	return err
}

func entriesStructurallyEqual(a, b []memory.Entry) bool {
	if len(a) != len(b) {
		return false
	}
	mapB := make(map[string]memory.Entry, len(b))
	for _, e := range b {
		mapB[e.ID] = e
	}
	for _, ea := range a {
		eb, ok := mapB[ea.ID]
		if !ok {
			return false
		}
		if ea.Title != eb.Title ||
			ea.Body != eb.Body ||
			ea.Kind != eb.Kind ||
			ea.Confidence != eb.Confidence ||
			ea.LineFrom != eb.LineFrom ||
			ea.LineTo != eb.LineTo ||
			ea.OrderKey != eb.OrderKey {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func fixtureToAddChange(scope string, m MemoryEntryFixture, source string) memory.Change {
	return memory.Change{
		Scope:      scope,
		ID:         m.ID,
		Action:     memory.ActionAdd,
		Title:      m.Title,
		Body:       m.Body,
		Source:     source,
		Origin:     memory.OriginSession,
		Kind:       m.Kind,
		Confidence: m.Confidence,
		LineFrom:   m.LineFrom,
		LineTo:     m.LineTo,
		SourceKind: dto.MemorySourceKind(m.SourceKind),
		Refs:       append([]string(nil), m.Refs...),
	}
}

func fixtureToEntry(m MemoryEntryFixture) memory.Entry {
	return memory.Entry{
		ID:         m.ID,
		Title:      m.Title,
		Body:       m.Body,
		Kind:       m.Kind,
		Confidence: m.Confidence,
		LineFrom:   m.LineFrom,
		LineTo:     m.LineTo,
		SourceKind: dto.MemorySourceKind(m.SourceKind),
		Refs:       append([]string(nil), m.Refs...),
	}
}

func elapsedMs(start time.Time) float64 {
	return float64(time.Since(start).Nanoseconds()) / 1e6
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) == 0 {
		return ""
	}
	return strings.TrimSpace(lines[len(lines)-1])
}

func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sortedSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	ca := append([]string(nil), a...)
	cb := append([]string(nil), b...)
	sort.Strings(ca)
	sort.Strings(cb)
	return slicesEqual(ca, cb)
}
