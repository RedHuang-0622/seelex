package consolidate

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store/memory"
)

// TestL1ConsolidationPromotesGlobalFactsImmediately 验证 D3：
// 单次 L1 热缓存提取同周期产出 L1 CRUD 与 L2 通用升格候选（零额外提取调用），
// 升格至 L2 全局记忆并携带跨层 refs 溯源指针。
func TestL1ConsolidationPromotesGlobalFactsImmediately(t *testing.T) {
	ctx := context.Background()
	projectBase := t.TempDir()
	globalBase := t.TempDir()

	replayer := &stubWarmReplayer{
		respFn: func(req WarmReplayRequest) (WarmReplayResponse, error) {
			plan := ExtractionPlan{
				L1Ops: []CRUDOp{{
					Action:     OpAdd,
					ID:         "win-ps-build",
					Kind:       memory.KindGotcha,
					Confidence: memory.ConfidenceObserved,
					Salience:   0.92,
					Title:      "Windows PowerShell 5.1 不支持 &&",
					Body:       "2026-12-25: 本地验证需用分号 ; 替代 && 串联命令。",
					Tags:       []string{"windows", "powershell"},
					Evidence:   []memory.Evidence{{SessionID: "sess-p1", FromTurn: 1, ToTurn: 2, Quote: "PowerShell 5.1不支持&&"}},
				}},
				GlobalPromotions: []PromotionCandidate{{
					ID:         "ps51-no-andand",
					Kind:       memory.KindGotcha,
					Confidence: memory.ConfidenceObserved,
					Salience:   0.92,
					Title:      "PowerShell 5.1 不支持 && 串联命令",
					Body:       "2026-12-25: Windows PowerShell 5.1 中禁止使用 &&，改用 ; 并检查 $LASTEXITCODE。",
					Tags:       []string{"powershell", "windows"},
					Evidence:   []memory.Evidence{{SessionID: "sess-p1", FromTurn: 1, ToTurn: 2, Quote: "PowerShell 5.1不支持&&"}},
				}},
			}
			raw, _ := json.Marshal(plan)
			return WarmReplayResponse{Text: string(raw), WarmCacheHit: true}, nil
		},
	}

	cfg := dto.DefaultMemoryConsolidationConfig()
	cons := NewConsolidator(DefaultLedgerAdapter{}, replayer, cfg)
	l2Queue := NewGlobalFIFOQueue(globalBase, DefaultLedgerAdapter{}, nil, cfg, RealClock{})

	res, err := cons.RunProjectTask(ctx, ConsolidationTask{
		ProjectID:      "repo-alpha",
		BaseDir:        projectBase,
		Scope:          memory.ScopeProject,
		SessionID:      "sess-p1",
		RightLine:      10,
		DeltaText:      "PowerShell 5.1 不支持 &&",
		ReplaySnapshot: []byte("warm-prefix"),
	})
	if err != nil {
		t.Fatalf("RunProjectTask failed: %v", err)
	}
	if len(res.GlobalPromotions) != 1 {
		t.Fatalf("expected 1 global promotion in same pass, got %d", len(res.GlobalPromotions))
	}
	if len(replayer.requests) != 1 {
		t.Fatalf("expected single LLM call for both L1 and L2, got %d", len(replayer.requests))
	}

	l2Queue.Enqueue(res.GlobalPromotions...)
	if err := l2Queue.Drain(ctx); err != nil {
		t.Fatalf("l2Queue.Drain failed: %v", err)
	}

	l2State, err := memory.Load(globalBase, memory.ScopeGlobal)
	if err != nil {
		t.Fatalf("Load L2 failed: %v", err)
	}
	if len(l2State.Entries) != 1 {
		t.Fatalf("expected 1 entry in L2, got %d", len(l2State.Entries))
	}
	e := l2State.Entries[0]
	if e.SourceKind != dto.MemorySourceL1Promotion {
		t.Fatalf("expected SourceKind=l1_promotion, got %q", e.SourceKind)
	}
	if len(e.Refs) != 1 || e.Refs[0] != "project:repo-alpha:win-ps-build" {
		t.Fatalf("expected cross-layer ref project:repo-alpha:win-ps-build, got %v", e.Refs)
	}
}

type stubSemanticMerger struct {
	mu    sync.Mutex
	calls int
}

func (m *stubSemanticMerger) Merge(_ context.Context, existing memory.Entry, incoming PromotionCandidate) (MergedEntry, error) {
	m.mu.Lock()
	m.calls++
	m.mu.Unlock()
	return MergedEntry{
		Title: existing.Title,
		Body:  existing.Body + " / " + incoming.Body,
		Tags:  append(existing.Tags, incoming.Tags...),
	}, nil
}

// TestL2FIFOMinHashDedupeAndSemilatticeCursors 验证 D10：
//  1. L2 单 FIFO 队列三档 MinHash 判重：
//     - <0.35 直接新增（DirectAdded）；
//     - >=0.85 同义表达 0-LLM 直接 AppendRefOnly（ZeroLLMDeduped，零 SemanticMerger 调用）；
//     - [0.35, 0.85) 局部相近走轻量语义合并（LightMerged）；
//  2. 多 goroutine 并发入队单 FIFO 顺序消化，零打回活锁；
//  3. 并半格 left_cursors 乱序/重试严格单调不倒退，旧 right_line <= left_line 自动跳过。
func TestL2FIFOMinHashDedupeAndSemilatticeCursors(t *testing.T) {
	ctx := context.Background()
	globalBase := t.TempDir()
	projectBase := t.TempDir()
	cfg := dto.DefaultMemoryConsolidationConfig()

	merger := &stubSemanticMerger{}
	l2 := NewGlobalFIFOQueue(globalBase, DefaultLedgerAdapter{}, merger, cfg, RealClock{})

	// 档位 3（<0.35）：首条直接写入。
	o1, err := l2.ProcessOne(ctx, PromotionCandidate{
		ID:         "ps51-rule",
		Kind:       memory.KindGotcha,
		Confidence: memory.ConfidenceObserved,
		Title:      "Windows PowerShell 5.1 command chaining",
		Body:       "Windows PowerShell 5.1 does not support double ampersand command chaining; use semicolon and check LASTEXITCODE.",
		Tags:       []string{"powershell", "windows"},
		SourceRef:  "project:repo-a:m-1",
	})
	if err != nil || o1.Action != L2ActionDirectAdded {
		t.Fatalf("expected direct_added, got %+v err=%v", o1, err)
	}

	// 档位 1（>=0.85）：来自另一项目的高度同义表达 → 0-LLM 直接合并 refs。
	o2, err := l2.ProcessOne(ctx, PromotionCandidate{
		ID:         "ps51-rule-dup",
		Kind:       memory.KindGotcha,
		Confidence: memory.ConfidenceObserved,
		Title:      "Windows PowerShell 5.1 command chaining",
		Body:       "Windows PowerShell 5.1 does not support double ampersand command chaining; use semicolon and check LASTEXITCODE.",
		Tags:       []string{"powershell"},
		SourceRef:  "project:repo-b:m-2",
	})
	if err != nil || o2.Action != L2ActionZeroLLMDeduped {
		t.Fatalf("expected zero_llm_deduped (>=0.85), got %+v err=%v", o2, err)
	}
	if merger.calls != 0 {
		t.Fatalf("expected 0 LLM merger calls on >=0.85 dedupe, got %d", merger.calls)
	}

	// 档位 2（[0.35, 0.85)）：构造中档重合文本（控制阈值区间确保稳定命中中档）。
	l2Mid := NewGlobalFIFOQueue(globalBase, DefaultLedgerAdapter{}, merger, dto.MemoryConsolidationConfig{
		MinHashHighThreshold: 0.99,
		MinHashMidThreshold:  0.12,
	}, RealClock{})
	o3, err := l2Mid.ProcessOne(ctx, PromotionCandidate{
		ID:         "ps51-extra",
		Kind:       memory.KindGotcha,
		Confidence: memory.ConfidenceObserved,
		Title:      "Windows PowerShell 5.1 encoding note",
		Body:       "Windows PowerShell 5.1 also needs UTF-8 no BOM for Go script generation.",
		Tags:       []string{"utf8"},
		SourceRef:  "project:repo-c:m-3",
	})
	if err != nil || o3.Action != L2ActionLightMerged {
		t.Fatalf("expected light_merged, got %+v err=%v", o3, err)
	}
	if merger.calls != 1 {
		t.Fatalf("expected 1 semantic merger call, got %d", merger.calls)
	}

	// 验证 L2 仍只有 1 条条目且合并了 3 个项目的跨层 refs。
	l2State, err := memory.Load(globalBase, memory.ScopeGlobal)
	if err != nil || len(l2State.Entries) != 1 {
		t.Fatalf("expected 1 deduplicated L2 entry, got %d err=%v", len(l2State.Entries), err)
	}
	if len(l2State.Entries[0].Refs) != 3 {
		t.Fatalf("expected 3 merged refs, got %v", l2State.Entries[0].Refs)
	}

	// 验证异步单 FIFO 队列并发投递无活锁。
	l2Async := NewGlobalFIFOQueue(t.TempDir(), DefaultLedgerAdapter{}, nil, cfg, RealClock{})
	l2Async.Start(ctx)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			l2Async.Enqueue(PromotionCandidate{
				ID:         "shared-rule",
				Kind:       memory.KindFact,
				Confidence: memory.ConfidenceObserved,
				Title:      "Always run gofmt before commit",
				Body:       "Run gofmt -l . and go vet ./... before creating any commit.",
				SourceRef:  "project:p:" + string(rune('a'+idx)),
			})
		}(i)
	}
	wg.Wait()
	drainCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := l2Async.Drain(drainCtx); err != nil {
		t.Fatalf("l2Async.Drain failed: %v", err)
	}
	_ = l2Async.Stop(drainCtx)
	stats := l2Async.Stats()
	if stats.TotalCandidates != 8 || stats.DirectAdded != 1 || stats.ZeroLLMDeduped != 7 {
		t.Fatalf("unexpected async FIFO stats: %+v", stats)
	}

	// 验证并半格 left_cursors 乱序重试零倒退：先推进到 50，再收到旧任务 right_line=30 必被跳过且水位仍为 50。
	replayer := &stubWarmReplayer{}
	cons := NewConsolidator(DefaultLedgerAdapter{}, replayer, cfg)
	if _, err := cons.RunProjectTask(ctx, ConsolidationTask{
		ProjectID: "p-semi",
		BaseDir:   projectBase,
		Scope:     memory.ScopeProject,
		SessionID: "s-1",
		RightLine: 50,
		DeltaText: "batch 50",
	}); err != nil {
		t.Fatalf("first RunProjectTask failed: %v", err)
	}
	resOld, err := cons.RunProjectTask(ctx, ConsolidationTask{
		ProjectID: "p-semi",
		BaseDir:   projectBase,
		Scope:     memory.ScopeProject,
		SessionID: "s-1",
		RightLine: 30,
		DeltaText: "stale batch 30",
	})
	if err != nil {
		t.Fatalf("stale RunProjectTask failed: %v", err)
	}
	if resOld.Report.SkippedReason != "no_delta" {
		t.Fatalf("expected stale task skipped with no_delta, got %q", resOld.Report.SkippedReason)
	}
	st, err := memory.LoadScopeState(projectBase, memory.ScopeProject)
	if err != nil || st.LeftCursors["s-1"] != 50 {
		t.Fatalf("semilattice cursor regressed: got %+v err=%v", st.LeftCursors, err)
	}
}
