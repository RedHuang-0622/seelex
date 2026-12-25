package memoryeval

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/kernel/memory/consolidate"
	"github.com/RedHuang-0622/seelex/store/memory"
)

// TestMemoryV2BaselineEvaluation 在未修改的生产代码（store/memory + kernel/memory/consolidate）上
// 运行全部 72 条记忆评估用例，输出完整的 Baseline Markdown 报告与逐例诊断明细。
func TestMemoryV2BaselineEvaluation(t *testing.T) {
	suite := DefaultSuite()
	report, diags, err := RunSuite(suite)
	if err != nil {
		t.Fatalf("RunSuite(DefaultSuite()) failed: %v", err)
	}
	if report.TotalCases != suite.TotalCases() {
		t.Fatalf("report.TotalCases = %d, want %d", report.TotalCases, suite.TotalCases())
	}

	t.Log("\n" + RenderMarkdownReport(*report))
	t.Log("\n" + RenderDiagnosticsMarkdown(diags))

	// 单独输出全部 12 条 L2 MinHash 判重用例的精确 Jaccard vs MinHash 估算表，便于定位阈值与签名维度调优空间
	var dedupeBuf strings.Builder
	dedupeBuf.WriteString("\n### L2 MinHash Per-Case Breakdown\n")
	dedupeBuf.WriteString("| Case | Status | Summary | Details |\n")
	dedupeBuf.WriteString("|---|---|---|---|\n")
	for _, d := range diags {
		if d.Category == CategoryL2MinHashDedupe {
			fmt.Fprintf(&dedupeBuf, "| `%s` | %s | %s | %s |\n",
				d.CaseID, d.Status, escapePipe(d.Summary), escapePipe(d.Details))
		}
	}
	t.Log(dedupeBuf.String())

	// 硬安全门禁：Dot 管辖隔离违规计数必须严格为 0
	if report.DotJurisdiction.ViolationCount != 0 {
		t.Errorf("HARD GATE FAILED: DotJurisdiction.ViolationCount = %d (want 0)", report.DotJurisdiction.ViolationCount)
	}
}

// BenchmarkMemoryEvalHotPaths 为 5 条记忆系统核心热路径建立 Baseline 性能与分配基线。
func BenchmarkMemoryEvalHotPaths(b *testing.B) {
	suite := DefaultSuite()

	// 1. Dyadic Range Search (64-entry sparse corpus)
	b.Run("DyadicRangeSearch", func(b *testing.B) {
		c := suite.RangeDyadicSearch[3] // rds-04: 64-entry sparse corpus
		entries := make([]memory.Entry, 0, len(c.Corpus))
		for _, m := range c.Corpus {
			entries = append(entries, fixtureToEntry(m))
		}
		idx := memory.BuildDyadicIndex(entries)
		q := dto.MemoryRangeQuery{
			LineFrom: c.LineFrom,
			LineTo:   c.LineTo,
			Contains: c.Query,
			Limit:    c.TopK,
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := idx.SearchInRange(q); err != nil {
				b.Fatal(err)
			}
		}
	})

	// 2. MinHash Dedupe (ComputeMinHash + BestMinHashMatch over 12 L2 entries)
	b.Run("MinHashDedupe", func(b *testing.B) {
		entries := make([]memory.Entry, 0, len(suite.L2MinHashDedupe))
		for _, c := range suite.L2MinHashDedupe {
			entries = append(entries, fixtureToEntry(c.ExistingL2))
		}
		idx := memory.BuildDyadicIndex(entries)
		candText := suite.L2MinHashDedupe[0].CandidateL1.Title + " " + suite.L2MinHashDedupe[0].CandidateL1.Body
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			sig := memory.ComputeMinHash(candText)
			_, _ = idx.BestMinHashMatch(sig)
		}
	})

	// 3. EDF Queue Push + Pop (burst workload)
	b.Run("EDFQueuePushPop", func(b *testing.B) {
		now := time.Unix(1_700_000_000, 0).UTC()
		tasks := make([]consolidate.ConsolidationTask, 16)
		for i := range tasks {
			tasks[i] = consolidate.ConsolidationTask{
				Scope:         memory.ScopeProject,
				ProjectID:     "proj-bench",
				SessionID:     fmt.Sprintf("sess-%d", i),
				RightLine:     uint64((i + 1) * 20),
				TokenEstimate: 10000 + i*3000,
				ExpireAt:      now.Add(time.Duration(30+i*15) * time.Second),
				EnqueuedAt:    now.Add(time.Duration(i) * time.Millisecond),
			}
		}
		q := consolidate.NewEDFTaskQueue()
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			for j := range tasks {
				q.Enqueue(tasks[j], now)
			}
			for q.Len() > 0 {
				q.Pop(now)
			}
		}
	})

	// 4. Arbiter CRUD Ops (revise + confidence guard + ACT-R check)
	b.Run("ArbiterCRUDOps", func(b *testing.B) {
		c := suite.TemporalConflictUpdate[0]
		existing := make([]memory.Entry, 0, len(c.InitialMemories))
		for _, m := range c.InitialMemories {
			existing = append(existing, fixtureToEntry(m))
		}
		idx := memory.BuildDyadicIndex(existing)
		ops := []consolidate.CRUDOp{{
			Action:     consolidate.OpRevise,
			ID:         c.TargetEntryID,
			Kind:       memory.KindDecision,
			Confidence: memory.ConfidenceObserved,
			Salience:   0.92,
			Title:      c.InitialMemories[0].Title,
			Body:       "初始化电商系统，订单与支付时间统一改为 int64 unix timestamp（毫秒）。",
			Evidence:   []memory.Evidence{{SessionID: "sess-ec-1", FromTurn: 9, ToTurn: 9, Quote: "统一改为 int64"}},
			RevisedBy:  "cons-bench",
		}}
		actx := consolidate.ArbiterContext{
			Scope:           memory.ScopeProject,
			ProjectID:       c.ProjectID,
			SessionID:       "sess-ec-1",
			ConsolidationID: "cons-bench",
			SourceKind:      dto.MemorySourceSession,
			Now:             time.Unix(1_700_000_000, 0).UTC(),
			CapacityCap:     memory.MaxEntries,
			ACTRDecay:       0.5,
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			_ = consolidate.ArbitrateCRUDOps(ops, existing, idx, actx, nil)
		}
	})

	// 5. Bilingual Tokenizer (CN + EN mixed)
	b.Run("Tokenizer", func(b *testing.B) {
		text := "Windows PowerShell 5.1 不支持 && 串联命令，必须用分号 ; 并检查 $LASTEXITCODE；SternBrocot 有理序键与 MersennePrime 2-adic 位图。"
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			_ = memory.Tokenize(text)
		}
	})
}
