package consolidate

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store/memory"
)

// DotTaskResult 是单次 Dot 专属记忆收敛的执行结果。
// 严格单向写入 ScopeDot，绝不产出 L2 升格或反写 L1。
type DotTaskResult struct {
	Report dto.MemoryConsolidationReport
}

// DotConsolidator 承载 Dot 的双源记忆收敛（dot_chat 与 managed_worker）：
//   - dot_chat：Dot 与用户对话的 3m 热窗收敛（带紧迫 TTL，在 dot:<dot_id> 队列中自然优先）；
//   - managed_worker：经 JurisdictionChecker 鉴权后的 Worker L1 增量与交付摘要（绝不读 Worker 原始对话）；
//   - 严禁反向写入 ScopeProject 或 ScopeGlobal（红线 1：单向汇聚、严禁回流）。
type DotConsolidator struct {
	ledger       LedgerPort
	replayer     WarmReplayPort
	jurisdiction JurisdictionChecker
	checker      PathChecker
	clock        Clock
	cfg          dto.MemoryConsolidationConfig
	idGen        func(now time.Time) string
}

// NewDotConsolidator 构造 Dot 双源管辖收敛器。
func NewDotConsolidator(
	ledger LedgerPort,
	replayer WarmReplayPort,
	jurisdiction JurisdictionChecker,
	cfg dto.MemoryConsolidationConfig,
	clock Clock,
) *DotConsolidator {
	if ledger == nil {
		ledger = DefaultLedgerAdapter{}
	}
	if clock == nil {
		clock = RealClock{}
	}
	if cfg.CacheTTL <= 0 {
		cfg = dto.DefaultMemoryConsolidationConfig()
	}
	return &DotConsolidator{
		ledger:       ledger,
		replayer:     replayer,
		jurisdiction: jurisdiction,
		checker:      OSPathChecker{},
		clock:        clock,
		cfg:          cfg,
		idGen: func(now time.Time) string {
			return fmt.Sprintf("dot-cons-%s-%d", now.UTC().Format("20060102-150405"), now.UTC().UnixNano()%1_000_000)
		},
	}
}

// RunDotTask 执行单次 Dot 专属记忆收敛，严格遵守四条治理红线：
//  1. 仅写入 memory.ScopeDot，绝不产生 L2 升格或回写 L1；
//  2. managed_worker 必须逐条通过 JurisdictionChecker 鉴权，越权返回 ErrNotInJurisdiction；
//  3. managed_worker 仅消费 WorkerDeliveries（L1 增量 + 交付摘要），强制忽略任何原始对话快照；
//  4. dot_chat 走热缓存重放并推进 Dot 域内并半格 left_cursors。
func (d *DotConsolidator) RunDotTask(ctx context.Context, task ConsolidationTask) (DotTaskResult, error) {
	if d.replayer == nil {
		return DotTaskResult{}, errors.New("consolidate: dot warm replay port must not be nil")
	}
	dotID := strings.TrimSpace(task.DotID)
	if dotID == "" {
		return DotTaskResult{}, errors.New("consolidate: dot task requires dot_id")
	}
	if task.Scope != "" && task.Scope != memory.ScopeDot {
		return DotTaskResult{}, fmt.Errorf("consolidate: dot consolidator only accepts scope=%q, got %q", memory.ScopeDot, task.Scope)
	}

	sourceKind := task.SourceKind
	if sourceKind == "" {
		if len(task.WorkerDeliveries) > 0 {
			sourceKind = dto.MemorySourceManagedWorker
		} else {
			sourceKind = dto.MemorySourceDotChat
		}
	}
	if sourceKind != dto.MemorySourceDotChat && sourceKind != dto.MemorySourceManagedWorker {
		return DotTaskResult{}, fmt.Errorf("consolidate: unsupported dot source_kind %q", sourceKind)
	}

	startedAt := d.clock.Now().UTC()
	consolidationID := d.idGen(startedAt)

	var (
		deltaText       string
		replaySnapshot  []byte
		degradedToDelta bool
		crossLayerRefs  []string
		incomingCursors map[string]uint64
		eventFrom       uint64
		eventTo         uint64
	)

	memState, idx, err := d.ledger.LoadWithIndex(task.BaseDir, memory.ScopeDot)
	if err != nil {
		return DotTaskResult{}, err
	}
	scopeState, err := d.ledger.LoadScopeState(task.BaseDir, memory.ScopeDot)
	if err != nil {
		return DotTaskResult{}, err
	}

	switch sourceKind {
	case dto.MemorySourceManagedWorker:
		if len(task.WorkerDeliveries) == 0 {
			return DotTaskResult{
				Report: dto.MemoryConsolidationReport{
					ConsolidationID: consolidationID,
					Scope:           memory.ScopeDot,
					DotID:           dotID,
					SourceKind:      sourceKind,
					SkippedReason:   "no_worker_deliveries",
					StartedAt:       startedAt,
					FinishedAt:      d.clock.Now().UTC(),
				},
			}, nil
		}
		if d.jurisdiction == nil {
			return DotTaskResult{}, fmt.Errorf("%w: jurisdiction checker not configured for dot %s", ErrNotInJurisdiction, dotID)
		}
		// 逐条校验管辖权，任一越权立即返回 not_in_jurisdiction。
		var b strings.Builder
		for _, del := range task.WorkerDeliveries {
			if err := d.jurisdiction.AuthorizeWorkerForDot(ctx, dotID, del.ProjectID, del.SessionID); err != nil {
				if errors.Is(err, ErrNotInJurisdiction) {
					return DotTaskResult{}, err
				}
				return DotTaskResult{}, fmt.Errorf("%w: %v", ErrNotInJurisdiction, err)
			}
			fmt.Fprintf(&b, "[project=%s session=%s lines=%d..%d]\n%s\n",
				del.ProjectID, del.SessionID, del.LineFrom, del.LineTo, strings.TrimSpace(del.Summary))
			for _, eid := range del.EntryIDs {
				if strings.TrimSpace(del.ProjectID) != "" && strings.TrimSpace(eid) != "" {
					crossLayerRefs = append(crossLayerRefs, fmt.Sprintf("project:%s:%s", strings.TrimSpace(del.ProjectID), strings.TrimSpace(eid)))
				}
			}
		}
		// 红线：managed_worker 绝不读取/透传 Worker 原始对话快照，仅消费已收敛的 L1 增量与交付摘要。
		deltaText = strings.TrimSpace(b.String())
		replaySnapshot = nil
		degradedToDelta = true

	case dto.MemorySourceDotChat:
		leftLine := scopeState.LeftCursors[task.SessionID]
		if task.RightLine > 0 && task.RightLine <= leftLine {
			return DotTaskResult{
				Report: dto.MemoryConsolidationReport{
					ConsolidationID: consolidationID,
					Scope:           memory.ScopeDot,
					DotID:           dotID,
					SessionID:       task.SessionID,
					SourceKind:      sourceKind,
					LineFrom:        leftLine,
					LineTo:          task.RightLine,
					SkippedReason:   "no_delta",
					StartedAt:       startedAt,
					FinishedAt:      d.clock.Now().UTC(),
				},
			}, nil
		}
		eventFrom = leftLine
		eventTo = task.RightLine
		deltaText = task.DeltaText
		replaySnapshot = task.ReplaySnapshot
		degradedToDelta = len(replaySnapshot) == 0
		if strings.TrimSpace(task.SessionID) != "" && task.RightLine > 0 {
			incomingCursors = map[string]uint64{task.SessionID: task.RightLine}
		}
	}

	var conflictCandidates []memory.Entry
	if idx != nil && len(idx.Entries) > 0 {
		mask := memory.ComputeTermMask(deltaText)
		conflictCandidates = idx.QueryByMask(0, math.MaxUint64, mask, defaultConflictCandidateLimit)
	}

	account := strings.TrimSpace(task.AccountOverride)
	if account == "" {
		account = d.cfg.AccountOverride
	}

	req := WarmReplayRequest{
		Scope:              memory.ScopeDot,
		DotID:              dotID,
		SessionID:          task.SessionID,
		SourceKind:         sourceKind,
		SystemPrompt:       buildDotSystemPrompt(dotID, sourceKind, startedAt),
		UserPrompt:         buildConsolidationUserPrompt(memory.ScopeDot, startedAt, conflictCandidates, deltaText, degradedToDelta),
		ReplaySnapshot:     replaySnapshot,
		DeltaText:          deltaText,
		ConflictCandidates: conflictCandidates,
		MaxTokens:          defaultReplayMaxOutputTokens,
		Account:            account,
	}

	resp, err := d.replayer.Replay(ctx, req)
	if err != nil {
		return DotTaskResult{}, err
	}

	plan, err := parseExtractionPlan(resp.Text)
	if err != nil {
		return DotTaskResult{}, err
	}

	// 强制挂载跨层 refs（便于后续 L1 改写反向标脏），并忽略模型可能误吐的任何 global_promotions（严禁回流 L2）。
	if len(crossLayerRefs) > 0 {
		for i := range plan.L1Ops {
			plan.L1Ops[i].Refs = mergeRefs(plan.L1Ops[i].Refs, crossLayerRefs)
		}
	}

	actx := ArbiterContext{
		Scope:           memory.ScopeDot,
		WorkDir:         task.WorkDir,
		SessionID:       task.SessionID,
		ConsolidationID: consolidationID,
		SourceKind:      sourceKind,
		SourceRef: dto.MemorySourceRef{
			SessionID: task.SessionID,
			EventFrom: eventFrom,
			EventTo:   eventTo,
		},
		Now:         startedAt,
		CapacityCap: memory.MaxEntries,
		ACTRDecay:   d.cfg.ACTRDecay,
	}

	arbPlan := ArbitrateCRUDOps(plan.L1Ops, memState.Entries, idx, actx, d.checker)

	if len(arbPlan.Changes) > 0 || len(incomingCursors) > 0 {
		if _, _, err := d.ledger.ApplyBatchWithCursors(ctx, task.BaseDir, memory.ScopeDot, arbPlan.Changes, incomingCursors); err != nil {
			return DotTaskResult{}, err
		}
	}

	finishedAt := d.clock.Now().UTC()
	usedTokens := resp.InputTokens + resp.OutputTokens
	if usedTokens <= 0 {
		usedTokens = task.TokenEstimate
	}

	report := dto.MemoryConsolidationReport{
		ConsolidationID: consolidationID,
		Scope:           memory.ScopeDot,
		DotID:           dotID,
		SessionID:       task.SessionID,
		SourceKind:      sourceKind,
		LineFrom:        eventFrom,
		LineTo:          eventTo,
		WarmCacheHit:    resp.WarmCacheHit && !degradedToDelta,
		DegradedToDelta: degradedToDelta,
		Added:           arbPlan.AddedIDs,
		Updated:         arbPlan.UpdatedIDs,
		Removed:         arbPlan.RemovedIDs,
		Skipped:         arbPlan.Skipped,
		UsedTokens:      usedTokens,
		DurationMS:      finishedAt.Sub(startedAt).Milliseconds(),
		StartedAt:       startedAt,
		FinishedAt:      finishedAt,
	}

	if err := d.ledger.AppendReport(ctx, task.BaseDir, memory.ScopeDot, report); err != nil {
		return DotTaskResult{}, err
	}

	return DotTaskResult{Report: report}, nil
}

func buildDotSystemPrompt(dotID string, sourceKind dto.MemorySourceKind, now time.Time) string {
	return fmt.Sprintf(
		"You are Seelex's memory consolidator for Dot=%s (source=%s). Today is %s. "+
			"Output STRICT JSON with l1_ops for this Dot's private dots_memory ONLY; leave global_promotions empty.",
		dotID, sourceKind, now.UTC().Format("2006-01-02"),
	)
}

// FanOutReceipt 记录 Worker L1 落盘后的 L2 ∥ Dot 双路异步并行扇出回执。
type FanOutReceipt struct {
	L2Enqueued         int
	DotTargetsEnqueued []string
	DotError           error
}

// FanOutAfterWorkerL1 在受 Dot 管辖的 Worker 完成单次 L1 落盘后，
// 异步并行扇出至两条完全独立、互不阻塞的支路：
//   - 支路 A：L2 Global FIFO 队列（去项目化通用规律）；
//   - 支路 B：经 JurisdictionChecker 鉴权的目标 dot:<dot_id> 队列（仅投递 L1 增量与交付摘要，绝不含 Worker 原文）。
func FanOutAfterWorkerL1(
	ctx context.Context,
	result ProjectTaskResult,
	l2Queue *GlobalFIFOQueue,
	dotQueue *QueueManager,
	jurisdiction JurisdictionChecker,
) FanOutReceipt {
	var (
		receipt FanOutReceipt
		wg      sync.WaitGroup
	)

	// 支路 A：异步投递 L2 Global FIFO 队列。
	if l2Queue != nil && len(result.GlobalPromotions) > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l2Queue.Enqueue(result.GlobalPromotions...)
			receipt.L2Enqueued = len(result.GlobalPromotions)
		}()
	}

	// 支路 B：异步鉴权并投递给所有有权消费该 Worker 的 dot:<dot_id> 队列。
	if dotQueue != nil && jurisdiction != nil && result.WorkerDelivery != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			delivery := *result.WorkerDelivery
			targets, err := jurisdiction.AuthorizedDotsForWorker(ctx, delivery.ProjectID, delivery.SessionID)
			if err != nil {
				receipt.DotError = err
				return
			}
			enqueued := make([]string, 0, len(targets))
			for _, target := range targets {
				dotQueue.Enqueue(ConsolidationTask{
					Scope:            memory.ScopeDot,
					DotID:            target.DotID,
					BaseDir:          target.BaseDir,
					SourceKind:       dto.MemorySourceManagedWorker,
					WorkerDeliveries: []hub.MemoryWorkerDelivery{delivery},
					// 刻意不填 ReplaySnapshot / ExpireAt：绝不传 Worker 原文，且让位给紧迫的 dot_chat。
				})
				enqueued = append(enqueued, target.DotID)
			}
			receipt.DotTargetsEnqueued = enqueued
		}()
	}

	wg.Wait()
	return receipt
}
