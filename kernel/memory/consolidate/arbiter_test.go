package consolidate

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store/memory"
)

// TestConflictRevisionPreservesRangeAndMarksUpperRefs 验证 D4：
// 电商场景 m-001 [1..20]（初始化电商系统 + 时间用 string）、m-002 [21..40]、新决策 m-003 [41..60]（时间改用 timestamp）：
//  1. 局部歧义修订仅覆写 m-001 的时间子句，保留“初始化电商系统”与原闭区间 [1..20]；
//  2. 记录 revision=1、revised_by=m-003、revision_reason；
//  3. 顺着跨层 refs 标脏 L2 Global 与 Dot 的 needs_recheck=true；
//  4. 按 consolidation_id 整批回滚后，L1 MEMORY.md 与 m-001 正文逐字节还原。
func TestConflictRevisionPreservesRangeAndMarksUpperRefs(t *testing.T) {
	ctx := context.Background()
	projectBase := t.TempDir()
	globalBase := t.TempDir()
	dotBase := t.TempDir()

	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	// 1. 预置 L1 电商条目：m-001 [1..20] 与 m-002 [21..40]。
	_, _, err := memory.ApplyBatchWithCursors(ctx, projectBase, memory.ScopeProject, []memory.Change{
		{
			Scope:      memory.ScopeProject,
			ID:         "m-001",
			Action:     memory.ActionAdd,
			Title:      "电商系统初始化与时间格式",
			Body:       "初始化电商系统，采用 Go 微服务架构；订单时间字段使用 string 存储。",
			Tags:       []string{"ecommerce", "time"},
			Kind:       memory.KindDecision,
			Confidence: memory.ConfidenceObserved,
			LineFrom:   1,
			LineTo:     20,
			OrderKey:   dto.RationalKey{P: 1, Q: 1},
			Time:       now.Add(-2 * time.Hour),
		},
		{
			Scope:      memory.ScopeProject,
			ID:         "m-002",
			Action:     memory.ActionAdd,
			Title:      "库存扣减幂等键",
			Body:       "库存服务采用 order_id + sku_id 作为幂等键。",
			Tags:       []string{"ecommerce", "inventory"},
			Kind:       memory.KindDecision,
			Confidence: memory.ConfidenceObserved,
			LineFrom:   21,
			LineTo:     40,
			OrderKey:   dto.RationalKey{P: 2, Q: 1},
			Time:       now.Add(-time.Hour),
		},
	}, map[string]uint64{"sess-ecom": 40})
	if err != nil {
		t.Fatalf("seed L1 failed: %v", err)
	}

	// 记录修订前 MEMORY.md 字节，用于后续回滚逐字节恒等断言。
	mdBeforeBytes, err := os.ReadFile(memory.MarkdownPath(projectBase, memory.ScopeProject))
	if err != nil {
		t.Fatalf("read initial MEMORY.md failed: %v", err)
	}

	// 2. 预置上层 L2 与 Dot 引用 project:ecom:m-001。
	if _, _, err := memory.ApplyBatchWithCursors(ctx, globalBase, memory.ScopeGlobal, []memory.Change{{
		Scope:      memory.ScopeGlobal,
		ID:         "global-time-rule",
		Action:     memory.ActionAdd,
		Title:      "订单时间存储习惯",
		Body:       "订单时间字段使用 string 存储。",
		Kind:       memory.KindFact,
		Confidence: memory.ConfidenceObserved,
		Refs:       []string{"project:ecom:m-001"},
	}}, nil); err != nil {
		t.Fatalf("seed L2 failed: %v", err)
	}
	if _, _, err := memory.ApplyBatchWithCursors(ctx, dotBase, memory.ScopeDot, []memory.Change{{
		Scope:      memory.ScopeDot,
		ID:         "dot-ecom-summary",
		Action:     memory.ActionAdd,
		Title:      "电商项目架构摘要",
		Body:       "电商项目已初始化，时间字段为 string。",
		Kind:       memory.KindFact,
		Confidence: memory.ConfidenceObserved,
		Refs:       []string{"project:ecom:m-001"},
	}}, nil); err != nil {
		t.Fatalf("seed Dot failed: %v", err)
	}

	// 3. 新一轮收敛（41..60）：新增 m-003 并将 m-001 做局部冲突修订。
	replayer := &stubWarmReplayer{
		respFn: func(req WarmReplayRequest) (WarmReplayResponse, error) {
			plan := ExtractionPlan{
				L1Ops: []CRUDOp{
					{
						Action:     OpAdd,
						ID:         "m-003",
						Kind:       memory.KindDecision,
						Confidence: memory.ConfidenceObserved,
						Salience:   0.95,
						Title:      "订单时间改为 Unix timestamp",
						Body:       "2026-12-25: 订单时间字段统一改为 int64 Unix timestamp 以支持时区无关排序。",
						Tags:       []string{"ecommerce", "time"},
						LineFrom:   41,
						LineTo:     60,
						Evidence:   []memory.Evidence{{SessionID: "sess-ecom", FromTurn: 41, ToTurn: 60, Quote: "时间改为 timestamp"}},
					},
					{
						Action:         OpRevise,
						ID:             "m-001",
						Kind:           memory.KindDecision,
						Confidence:     memory.ConfidenceObserved,
						Salience:       0.95,
						Title:          "电商系统初始化与时间格式",
						Body:           "初始化电商系统，采用 Go 微服务架构；订单时间字段已修订为 int64 Unix timestamp 存储（原 string 方案废止）。",
						Tags:           []string{"ecommerce", "time"},
						RevisedBy:      "m-003",
						RevisionReason: "timestamp supersedes string for timezone-safe ordering",
						Evidence:       []memory.Evidence{{SessionID: "sess-ecom", FromTurn: 41, ToTurn: 60, Quote: "时间改为 timestamp"}},
					},
				},
			}
			raw, _ := json.Marshal(plan)
			return WarmReplayResponse{Text: string(raw), WarmCacheHit: true}, nil
		},
	}

	notifier := &StoreUpperRefNotifier{
		Ledger:        DefaultLedgerAdapter{},
		GlobalBaseDir: globalBase,
		DotTargets:    []DotTarget{{DotID: "dot-pm", BaseDir: dotBase}},
	}
	cons := NewConsolidator(
		DefaultLedgerAdapter{},
		replayer,
		dto.DefaultMemoryConsolidationConfig(),
		WithUpperRefNotifier(notifier),
		WithIDGenerator(func(time.Time) string { return "cons-ecom-rev-1" }),
	)

	res, err := cons.RunProjectTask(ctx, ConsolidationTask{
		ProjectID:      "ecom",
		BaseDir:        projectBase,
		Scope:          memory.ScopeProject,
		SessionID:      "sess-ecom",
		RightLine:      60,
		DeltaText:      "电商订单时间字段从 string 改为 timestamp",
		ReplaySnapshot: []byte("warm-snapshot"),
		SourceKind:     dto.MemorySourceSession,
	})
	if err != nil {
		t.Fatalf("RunProjectTask failed: %v", err)
	}

	// 验证 m-001 保留原闭区间 [1..20]、保留未冲突子句，且记录 revision/revised_by/revision_reason。
	state, err := memory.Load(projectBase, memory.ScopeProject)
	if err != nil {
		t.Fatalf("Load L1 failed: %v", err)
	}
	var m1, m3 *memory.Entry
	for i := range state.Entries {
		switch state.Entries[i].ID {
		case "m-001":
			m1 = &state.Entries[i]
		case "m-003":
			m3 = &state.Entries[i]
		}
	}
	if m1 == nil || m3 == nil {
		t.Fatalf("expected both m-001 and m-003 present, got %+v", state.Entries)
	}
	if m1.LineFrom != 1 || m1.LineTo != 20 {
		t.Fatalf("m-001 range drifted: got [%d..%d], want [1..20]", m1.LineFrom, m1.LineTo)
	}
	if !strings.Contains(m1.Body, "初始化电商系统") || !strings.Contains(m1.Body, "timestamp") {
		t.Fatalf("m-001 partial revision body invalid: %q", m1.Body)
	}
	if m1.Revision != 1 || m1.RevisedBy != "m-003" || m1.RevisionReason == "" {
		t.Fatalf("m-001 revision metadata missing: rev=%d by=%q reason=%q", m1.Revision, m1.RevisedBy, m1.RevisionReason)
	}
	if m3.LineFrom != 41 || m3.LineTo != 60 {
		t.Fatalf("m-003 range mismatch: got [%d..%d], want [41..60]", m3.LineFrom, m3.LineTo)
	}

	// 验证上层 L2 与 Dot 均被反向标脏 needs_recheck=true。
	if len(res.Report.MarkedRecheck) != 2 {
		t.Fatalf("expected 2 upper refs marked recheck, got %v", res.Report.MarkedRecheck)
	}
	l2State, err := memory.Load(globalBase, memory.ScopeGlobal)
	if err != nil || len(l2State.Entries) != 1 || !l2State.Entries[0].NeedsRecheck {
		t.Fatalf("expected L2 entry needs_recheck=true, got %+v err=%v", l2State.Entries, err)
	}
	dotState, err := memory.Load(dotBase, memory.ScopeDot)
	if err != nil || len(dotState.Entries) != 1 || !dotState.Entries[0].NeedsRecheck {
		t.Fatalf("expected Dot entry needs_recheck=true, got %+v err=%v", dotState.Entries, err)
	}

	// 4. 整批回滚 cons-ecom-rev-1 并校验 MEMORY.md 逐字节还原。
	rb, err := memory.RollbackConsolidation(ctx, projectBase, memory.ScopeProject, "cons-ecom-rev-1")
	if err != nil {
		t.Fatalf("RollbackConsolidation failed: %v", err)
	}
	if len(rb.RolledBackIDs) != 2 {
		t.Fatalf("expected 2 rolled back IDs (m-001, m-003), got %v", rb.RolledBackIDs)
	}
	mdAfterBytes, err := os.ReadFile(memory.MarkdownPath(projectBase, memory.ScopeProject))
	if err != nil {
		t.Fatalf("read rolled-back MEMORY.md failed: %v", err)
	}
	if string(mdAfterBytes) != string(mdBeforeBytes) {
		t.Fatalf("MEMORY.md after rollback is not byte-exact!\n--- before ---\n%s\n--- after ---\n%s", mdBeforeBytes, mdAfterBytes)
	}
}

type mapPathChecker map[string]bool

func (m mapPathChecker) Exists(_, relPath string) bool { return m[relPath] }

// TestArbiterGuardsSecretObservedAndACTRColdArchive 验证裁决器的密钥拦截、observed>inferred、
// Stern-Brocot 拆条插槽与 ACT-R 冷归档保护 decision/gotcha。
func TestArbiterGuardsSecretObservedAndACTRColdArchive(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	existing := []memory.Entry{
		{
			ID:         "e-cold-fact",
			Title:      "Old trivial fact",
			Body:       "Some old transient note",
			Kind:       memory.KindFact,
			Confidence: memory.ConfidenceObserved,
			OrderKey:   dto.RationalKey{P: 1, Q: 1},
			Activation: dto.MemoryActivation{Hits: 1, LastUsedTS: now.Add(-30 * 24 * time.Hour).Unix()},
		},
		{
			ID:         "e-core-decision",
			Title:      "Core architecture decision",
			Body:       "Store root package stays mechanism-only",
			Kind:       memory.KindDecision,
			Confidence: memory.ConfidenceObserved,
			OrderKey:   dto.RationalKey{P: 2, Q: 1},
			Activation: dto.MemoryActivation{Hits: 1, LastUsedTS: now.Add(-30 * 24 * time.Hour).Unix()},
		},
	}

	ops := []CRUDOp{
		// 1. SecretGuard 硬拦截
		{
			Action:     OpAdd,
			ID:         "secret-leak",
			Kind:       memory.KindFact,
			Confidence: memory.ConfidenceObserved,
			Salience:   0.95,
			Title:      "API key",
			Body:       "Use sk-1234567890abcdef1234567890 for prod",
			Evidence:   []memory.Evidence{{Quote: "token"}},
		},
		// 2. observed > inferred 不可降级
		{
			Action:     OpUpdate,
			ID:         "e-core-decision",
			Kind:       memory.KindDecision,
			Confidence: memory.ConfidenceInferred,
			Salience:   0.9,
			Title:      "Core architecture decision",
			Body:       "Maybe change store root",
			Evidence:   []memory.Evidence{{Quote: "maybe"}},
		},
		// 3. pointer 路径校验失败
		{
			Action:     OpAdd,
			ID:         "missing-pointer",
			Kind:       memory.KindPointer,
			Confidence: memory.ConfidenceObserved,
			Salience:   0.9,
			Title:      "Missing file",
			Body:       "See does/not/exist.go for details",
			Evidence:   []memory.Evidence{{Quote: "does/not/exist.go"}},
		},
		// 4. Stern-Brocot 中间插槽 (1/1 与 2/1 间插 3/2) + 触发容量上限 2 的 ACT-R 冷归档
		{
			Action:         OpAdd,
			ID:             "e-mid-split",
			Kind:           memory.KindGotcha,
			Confidence:     memory.ConfidenceObserved,
			Salience:       0.9,
			Title:          "Split middle entry",
			Body:           "Inserted cleanly between 1/1 and 2/1",
			InsertAfterID:  "e-cold-fact",
			InsertBeforeID: "e-core-decision",
			Evidence:       []memory.Evidence{{Quote: "split"}},
		},
	}

	plan := ArbitrateCRUDOps(ops, existing, nil, ArbiterContext{
		Scope:           memory.ScopeProject,
		WorkDir:         "/workspace",
		ConsolidationID: "cons-arb-1",
		SourceKind:      dto.MemorySourceSession,
		Now:             now,
		CapacityCap:     2,
		ACTRDecay:       0.5,
	}, mapPathChecker{"exists/file.go": true})

	// 校验 3 条被跳过原因。
	reasons := map[string]string{}
	for _, sk := range plan.Skipped {
		reasons[sk.ID] = sk.Reason
	}
	if reasons["secret-leak"] != "secret_detected" {
		t.Fatalf("expected secret_detected, got %q", reasons["secret-leak"])
	}
	if reasons["e-core-decision"] != "inferred_cannot_override_observed" {
		t.Fatalf("expected inferred_cannot_override_observed, got %q", reasons["e-core-decision"])
	}
	if reasons["missing-pointer"] != "path_not_found" {
		t.Fatalf("expected path_not_found, got %q", reasons["missing-pointer"])
	}

	// 校验 ACT-R 冷归档淘汰 e-cold-fact 而保护 e-core-decision（+1.5 decision 加权）。
	if len(plan.ArchivedIDs) != 1 || plan.ArchivedIDs[0] != "e-cold-fact" {
		t.Fatalf("expected ACT-R cold archive to evict e-cold-fact, got %v", plan.ArchivedIDs)
	}
	if len(plan.Changes) != 2 || plan.Changes[0].Action != memory.ActionRemove || plan.Changes[0].ID != "e-cold-fact" {
		t.Fatalf("expected cold-archive remove prepended before add, got %+v", plan.Changes)
	}
	added := plan.Changes[1]
	if added.OrderKey != (dto.RationalKey{P: 3, Q: 2}) {
		t.Fatalf("expected Stern-Brocot mediant 3/2, got %+v", added.OrderKey)
	}
}

// TestExtractSessionDigestAndSecretGuard 验证冷兜底摘要裁剪（跳过 tool 正文与 reasoning）与密钥守门。
func TestExtractSessionDigestAndSecretGuard(t *testing.T) {
	if hit, rule := ContainsSecret("postgres://admin:supersecret@db.internal:5432/prod"); !hit || rule != "dsn_credentials" {
		t.Fatalf("expected dsn_credentials hit, got hit=%v rule=%q", hit, rule)
	}
	if hit, _ := ContainsSecret("normal architecture note without secrets"); hit {
		t.Fatal("unexpected secret hit on clean text")
	}

	digest, err := ExtractSessionDigest(SessionTranscript{
		Meta: SessionMeta{SessionID: "s-cold", HeadSeq: 5},
		Events: []SessionEvent{
			{Seq: 1, Role: "user", Text: "Fix PowerShell build script"},
			{Seq: 2, Role: "assistant", Reasoning: "SECRET_REASONING_SHOULD_SKIP", Text: "Thinking...\n\nFixed by replacing && with ;.", ToolCalls: []ToolCallSummary{{Name: "edit_file", OK: true}}},
			{Seq: 3, Role: "tool", Text: "HUGE_TOOL_OUTPUT_SHOULD_SKIP"},
		},
	}, 200)
	if err != nil {
		t.Fatalf("ExtractSessionDigest failed: %v", err)
	}
	if strings.Contains(digest.DigestText, "SECRET_REASONING") || strings.Contains(digest.DigestText, "HUGE_TOOL_OUTPUT") {
		t.Fatalf("digest leaked reasoning or tool output: %s", digest.DigestText)
	}
	if !strings.Contains(digest.DigestText, "edit_file(ok)") || !strings.Contains(digest.DigestText, "Fixed by replacing && with ;.") {
		t.Fatalf("digest missing expected tool summary or conclusion: %s", digest.DigestText)
	}
}

func TestArbiterL1MinHashNearDuplicateGuard(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	existing := []memory.Entry{
		{
			ID:         "ps-chaining-1",
			Title:      "PowerShell 5.1 command chaining pitfall 0",
			Body:       "Windows PowerShell 5.1 does not support && chaining operator; use semicolon and check LASTEXITCODE case 0",
			Kind:       memory.KindGotcha,
			Confidence: memory.ConfidenceObserved,
		},
	}

	ops := []CRUDOp{
		// 1. 同 Kind 近重复（新 ID）-> 应被 l1_minhash_duplicate 拦截
		{
			Action:     OpAdd,
			ID:         "ps-chaining-dup-existing",
			Kind:       memory.KindGotcha,
			Confidence: memory.ConfidenceObserved,
			Salience:   0.90,
			Title:      "PowerShell 5.1 command chaining pitfall 1",
			Body:       "Windows PowerShell 5.1 does not support && chaining operator; use semicolon and check LASTEXITCODE case 1",
			Evidence:   []memory.Evidence{{Quote: "PowerShell 5.1"}},
		},
		// 2. 不同 Kind -> 不拦截
		{
			Action:     OpAdd,
			ID:         "ps-chaining-as-decision",
			Kind:       memory.KindDecision,
			Confidence: memory.ConfidenceObserved,
			Salience:   0.90,
			Title:      "PowerShell 5.1 command chaining pitfall 2",
			Body:       "Windows PowerShell 5.1 does not support && chaining operator; use semicolon and check LASTEXITCODE case 2",
			Evidence:   []memory.Evidence{{Quote: "PowerShell 5.1"}},
		},
		// 3. 语义不同但同 Kind -> 不拦截
		{
			Action:     OpAdd,
			ID:         "cgo-windows-gotcha",
			Kind:       memory.KindGotcha,
			Confidence: memory.ConfidenceObserved,
			Salience:   0.90,
			Title:      "Windows CGO disabled by default",
			Body:       "When CGO_ENABLED=0 on Windows local environment, race detector cannot run and must not be claimed as passed.",
			Evidence:   []memory.Evidence{{Quote: "CGO_ENABLED=0"}},
		},
		// 4. 批内同 Kind 近重复（不同标题但语义高度重叠）-> 应被 l1_minhash_duplicate 拦截
		{
			Action:     OpAdd,
			ID:         "cgo-windows-gotcha-dup",
			Kind:       memory.KindGotcha,
			Confidence: memory.ConfidenceObserved,
			Salience:   0.90,
			Title:      "Windows CGO disabled by default note",
			Body:       "When CGO_ENABLED=0 on Windows local environment, race detector cannot run and must not be claimed as passed",
			Evidence:   []memory.Evidence{{Quote: "CGO_ENABLED=0"}},
		},
		// 5. 显式 revise 原 ID -> 不被拦截
		{
			Action:         OpRevise,
			ID:             "ps-chaining-1",
			Kind:           memory.KindGotcha,
			Confidence:     memory.ConfidenceObserved,
			Salience:       0.90,
			Title:          "PowerShell 5.1 command chaining pitfall 0",
			Body:           "Windows PowerShell 5.1 does not support && chaining operator; use semicolon and check LASTEXITCODE (revised).",
			RevisedBy:      "ps-rev",
			RevisionReason: "clarify wording",
			Evidence:       []memory.Evidence{{Quote: "PowerShell 5.1"}},
		},
	}

	plan := ArbitrateCRUDOps(ops, existing, nil, ArbiterContext{
		Scope:           memory.ScopeProject,
		ConsolidationID: "cons-l1-dedupe",
		SourceKind:      dto.MemorySourceSession,
		Now:             now,
		CapacityCap:     memory.MaxEntries,
		ACTRDecay:       0.5,
	}, nil)

	reasons := map[string]string{}
	for _, sk := range plan.Skipped {
		reasons[sk.ID] = sk.Reason
	}
	if reasons["ps-chaining-dup-existing"] != "l1_minhash_duplicate" {
		t.Fatalf("expected ps-chaining-dup-existing skipped with l1_minhash_duplicate, got %q", reasons["ps-chaining-dup-existing"])
	}
	if reasons["cgo-windows-gotcha-dup"] != "l1_minhash_duplicate" {
		t.Fatalf("expected cgo-windows-gotcha-dup skipped with l1_minhash_duplicate, got %q", reasons["cgo-windows-gotcha-dup"])
	}
	if len(plan.AddedIDs) != 2 {
		t.Fatalf("expected 2 added IDs (ps-chaining-as-decision, cgo-windows-gotcha), got %v", plan.AddedIDs)
	}
	if len(plan.RevisedIDs) != 1 || plan.RevisedIDs[0] != "ps-chaining-1" {
		t.Fatalf("expected ps-chaining-1 revised, got %v", plan.RevisedIDs)
	}
}
