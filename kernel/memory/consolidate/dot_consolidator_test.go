package consolidate

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store/memory"
)

type stubJurisdiction struct {
	allowed map[string]bool // "dotID|projectID|sessionID"
	targets map[string][]DotTarget
}

func (s *stubJurisdiction) AuthorizeWorkerForDot(_ context.Context, dotID, projectID, workerSessionID string) error {
	if s.allowed[dotID+"|"+projectID+"|"+workerSessionID] {
		return nil
	}
	return ErrNotInJurisdiction
}

func (s *stubJurisdiction) AuthorizedDotsForWorker(_ context.Context, projectID, workerSessionID string) ([]DotTarget, error) {
	return s.targets[projectID+"|"+workerSessionID], nil
}

// TestDotDualSourceConsolidationRespectsJurisdiction 验证 D7：
//  1. 同 Dot 双源（dot_chat + managed_worker）进入同一 dot:<dot_id> 队列，dot_chat 因紧迫 TTL 自动优先出队；
//  2. 未授权项目/Worker 严格返回 ErrNotInJurisdiction（not_in_jurisdiction）；
//  3. managed_worker 仅消费 L1 增量与交付摘要，强制忽略 Worker 原始对话快照；
//  4. 严禁反向回流至 L1 或 L2（即便模型误吐 global_promotions 也丢弃，仅写入 ScopeDot）；
//  5. Worker L1 落盘后双路异步并行扇出：L2 Global FIFO ∥ 受权 dot:<dot_id> 互不阻塞。
func TestDotDualSourceConsolidationRespectsJurisdiction(t *testing.T) {
	ctx := context.Background()
	dotBase := t.TempDir()
	globalBase := t.TempDir()
	projectBase := t.TempDir()
	now := time.Date(2026, 12, 25, 16, 0, 0, 0, time.UTC)

	// 1. 验证 dot:<dot_id> 队列中 dot_chat（带 TTL）优先于 managed_worker（无 TTL）。
	dotQ := NewEDFTaskQueue()
	dotQ.Enqueue(ConsolidationTask{
		Scope:      memory.ScopeDot,
		DotID:      "dot-alpha",
		SourceKind: dto.MemorySourceManagedWorker,
		WorkerDeliveries: []hub.MemoryWorkerDelivery{{
			ProjectID: "proj-auth",
			SessionID: "w-1",
			Summary:   "L1 delivery",
		}},
		TokenEstimate: 4000,
	}, now)
	dotQ.Enqueue(ConsolidationTask{
		Scope:         memory.ScopeDot,
		DotID:         "dot-alpha",
		SessionID:     "dot-chat-1",
		SourceKind:    dto.MemorySourceDotChat,
		TokenEstimate: 4000,
		ExpireAt:      now.Add(120 * time.Second),
	}, now)

	first, _ := dotQ.Pop(now)
	if first.SourceKind != dto.MemorySourceDotChat {
		t.Fatalf("expected dot_chat to preempt managed_worker in dot queue, got %q", first.SourceKind)
	}

	// 2. 验证未授权项目/Worker 返回 ErrNotInJurisdiction。
	jurisdiction := &stubJurisdiction{
		allowed: map[string]bool{
			"dot-alpha|proj-auth|w-1": true,
		},
		targets: map[string][]DotTarget{
			"proj-auth|w-1": {{DotID: "dot-alpha", BaseDir: dotBase}},
		},
	}

	replayer := &stubWarmReplayer{
		respFn: func(req WarmReplayRequest) (WarmReplayResponse, error) {
			// 模型故意返回 global_promotions，验证 DotConsolidator 严禁回流至 L2。
			plan := ExtractionPlan{
				L1Ops: []CRUDOp{{
					Action:     OpAdd,
					ID:         "dot-proj-milestone",
					Kind:       memory.KindFact,
					Confidence: memory.ConfidenceObserved,
					Salience:   0.9,
					Title:      "proj-auth M1 完成",
					Body:       "2026-12-25: Worker w-1 已完成 proj-auth M1 交付。",
					Evidence:   []memory.Evidence{{SessionID: "w-1", Quote: "M1 交付"}},
				}},
				GlobalPromotions: []PromotionCandidate{{
					ID:         "forbidden-dot-to-l2",
					Kind:       memory.KindFact,
					Confidence: memory.ConfidenceObserved,
					Title:      "Dot private secret",
					Body:       "Must NEVER leak to L2",
					Evidence:   []memory.Evidence{{Quote: "private"}},
				}},
			}
			raw, _ := json.Marshal(plan)
			return WarmReplayResponse{Text: string(raw), WarmCacheHit: len(req.ReplaySnapshot) > 0}, nil
		},
	}

	cfg := dto.DefaultMemoryConsolidationConfig()
	dotCons := NewDotConsolidator(DefaultLedgerAdapter{}, replayer, jurisdiction, cfg, RealClock{})

	_, err := dotCons.RunDotTask(ctx, ConsolidationTask{
		Scope:      memory.ScopeDot,
		DotID:      "dot-alpha",
		BaseDir:    dotBase,
		SourceKind: dto.MemorySourceManagedWorker,
		WorkerDeliveries: []hub.MemoryWorkerDelivery{{
			ProjectID: "proj-unauthorized",
			SessionID: "w-evil",
			Summary:   "secret project",
		}},
	})
	if !errors.Is(err, ErrNotInJurisdiction) || !strings.Contains(err.Error(), "not_in_jurisdiction") {
		t.Fatalf("expected ErrNotInJurisdiction, got %v", err)
	}

	// 3. 验证合法 managed_worker：强制忽略误传的 ReplaySnapshot（不读 Worker 原文），仅写入 ScopeDot。
	res, err := dotCons.RunDotTask(ctx, ConsolidationTask{
		Scope:          memory.ScopeDot,
		DotID:          "dot-alpha",
		BaseDir:        dotBase,
		SourceKind:     dto.MemorySourceManagedWorker,
		ReplaySnapshot: []byte("RAW_WORKER_TRANSCRIPT_MUST_BE_IGNORED"),
		WorkerDeliveries: []hub.MemoryWorkerDelivery{{
			ProjectID: "proj-auth",
			SessionID: "w-1",
			LineFrom:  1,
			LineTo:    20,
			Summary:   "[m-1] M1 交付完成",
			EntryIDs:  []string{"m-1"},
		}},
	})
	if err != nil {
		t.Fatalf("authorized RunDotTask failed: %v", err)
	}
	if len(res.Report.Added) != 1 || res.Report.Added[0] != "dot-proj-milestone" {
		t.Fatalf("unexpected dot added: %v", res.Report.Added)
	}
	// 确认 WarmReplayPort 未收到 Worker 原始快照。
	replayer.mu.Lock()
	lastReq := replayer.requests[len(replayer.requests)-1]
	replayer.mu.Unlock()
	if len(lastReq.ReplaySnapshot) != 0 {
		t.Fatalf("managed_worker must NEVER forward raw worker ReplaySnapshot")
	}

	// 确认数据仅落盘在 ScopeDot，L2 与 L1 保持零写入。
	dotState, err := memory.Load(dotBase, memory.ScopeDot)
	if err != nil || len(dotState.Entries) != 1 || dotState.Entries[0].SourceKind != dto.MemorySourceManagedWorker {
		t.Fatalf("unexpected dot state: %+v err=%v", dotState.Entries, err)
	}
	if len(dotState.Entries[0].Refs) != 1 || dotState.Entries[0].Refs[0] != "project:proj-auth:m-1" {
		t.Fatalf("expected cross-layer ref on dot entry, got %v", dotState.Entries[0].Refs)
	}
	l2State, _ := memory.Load(globalBase, memory.ScopeGlobal)
	if len(l2State.Entries) != 0 {
		t.Fatalf("Dot consolidation must NEVER write back to L2, got %d entries", len(l2State.Entries))
	}

	// 4. 验证 Worker L1 落盘后的双路异步并行扇出（L2 Global FIFO ∥ dot:<dot_id>）。
	l2Queue := NewGlobalFIFOQueue(globalBase, DefaultLedgerAdapter{}, nil, cfg, RealClock{})
	dotDone := make(chan ConsolidationTask, 1)
	dotMgr := NewQueueManager(2, func(ctx context.Context, task ConsolidationTask) (dto.MemoryConsolidationReport, error) {
		dotDone <- task
		r, err := dotCons.RunDotTask(ctx, task)
		return r.Report, err
	}, RealClock{})
	defer func() { _ = dotMgr.Shutdown(context.Background()) }()

	workerReplayer := &stubWarmReplayer{
		respFn: func(req WarmReplayRequest) (WarmReplayResponse, error) {
			plan := ExtractionPlan{
				L1Ops: []CRUDOp{{
					Action:     OpAdd,
					ID:         "m-fanout",
					Kind:       memory.KindDecision,
					Confidence: memory.ConfidenceObserved,
					Salience:   0.9,
					Title:      "Adopt gRPC health check",
					Body:       "2026-12-25: Standardized gRPC health probes.",
					Evidence:   []memory.Evidence{{SessionID: "w-1", Quote: "gRPC health"}},
				}},
				GlobalPromotions: []PromotionCandidate{{
					ID:         "grpc-health-best-practice",
					Kind:       memory.KindDecision,
					Confidence: memory.ConfidenceObserved,
					Salience:   0.9,
					Title:      "Standardize gRPC health probes",
					Body:       "2026-12-25: Expose standard grpc.health.v1 probe on all services.",
					Evidence:   []memory.Evidence{{SessionID: "w-1", Quote: "gRPC health"}},
				}},
			}
			raw, _ := json.Marshal(plan)
			return WarmReplayResponse{Text: string(raw), WarmCacheHit: true}, nil
		},
	}
	workerCons := NewConsolidator(DefaultLedgerAdapter{}, workerReplayer, cfg)
	l1Res, err := workerCons.RunProjectTask(ctx, ConsolidationTask{
		ProjectID:      "proj-auth",
		BaseDir:        projectBase,
		Scope:          memory.ScopeProject,
		SessionID:      "w-1",
		RightLine:      15,
		DeltaText:      "gRPC health",
		ReplaySnapshot: []byte("worker-warm"),
	})
	if err != nil {
		t.Fatalf("worker RunProjectTask failed: %v", err)
	}

	fanReceipt := FanOutAfterWorkerL1(ctx, l1Res, l2Queue, dotMgr, jurisdiction)
	if fanReceipt.L2Enqueued != 1 || len(fanReceipt.DotTargetsEnqueued) != 1 || fanReceipt.DotTargetsEnqueued[0] != "dot-alpha" {
		t.Fatalf("unexpected fan-out receipt: %+v", fanReceipt)
	}

	if err := l2Queue.Drain(ctx); err != nil {
		t.Fatalf("l2Queue.Drain failed: %v", err)
	}
	select {
	case dotTask := <-dotDone:
		if dotTask.SourceKind != dto.MemorySourceManagedWorker || len(dotTask.ReplaySnapshot) != 0 {
			t.Fatalf("dot fan-out task must be managed_worker without raw snapshot: %+v", dotTask)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for dot fan-out execution")
	}

	l2After, _ := memory.Load(globalBase, memory.ScopeGlobal)
	if len(l2After.Entries) != 1 {
		t.Fatalf("expected 1 entry in L2 after fan-out, got %d", len(l2After.Entries))
	}
}
