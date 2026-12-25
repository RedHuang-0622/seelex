package dotsessiondapp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/kernel/memory/consolidate"
	storememory "github.com/RedHuang-0622/seelex/store/memory"
)

const defaultDotMemoryEnqueueTimeout = 10 * time.Second

// DispatchLedgerSource 是 Dot 派工账本的只读窄端口（唯一事实源：store/dot 派工账本）。
// 刻意不暴露任何 Worker 原始对话读面，从结构上杜绝读取 Worker 原文。
type DispatchLedgerSource interface {
	DispatchRecords(ctx context.Context) ([]dto.TaskDispatchKVView, error)
}

type dotLedgerDispatchSourceAdapter struct {
	ledger *dotLedgerChildSessions
}

func (a dotLedgerDispatchSourceAdapter) DispatchRecords(ctx context.Context) ([]dto.TaskDispatchKVView, error) {
	if a.ledger == nil {
		return nil, errors.New("dot memory consolidation: dispatch ledger not configured")
	}
	return a.ledger.dispatchRecords(ctx)
}

// DotMemoryConsolidationBridgeConfig 是 DotMemoryConsolidationBridge 的装配参数。
type DotMemoryConsolidationBridgeConfig struct {
	DotID          string
	DataRoot       string
	BaseDir        string
	Config         dto.MemoryConsolidationConfig
	Clock          consolidate.Clock
	EnqueueTimeout time.Duration
	Jurisdiction   consolidate.JurisdictionChecker
	Ledger         DispatchLedgerSource
	OnError        func(sourceKind dto.MemorySourceKind, sessionID string, err error)
}

// DotMemoryConsolidationBridge 承载 Dot 的双源记忆收敛桥接（M4）：
//   - Source 1 (dot_chat)：Dot 与用户对话的 3 分钟空闲热缓存收敛，
//     携带紧迫 TTL（ExpireAt = turnEnd + CacheTTL）投递至 dot:<dot_id> 队列；
//   - Source 2 (managed_worker)：仅消费经管辖权鉴权的 Worker L1 增量与派工账本交付摘要，
//     绝不读取 Worker 原始对话，也不携带 ReplaySnapshot / 紧迫 TTL，确保在 dot:<dot_id>
//     队列中自动让位给 dot_chat。
type DotMemoryConsolidationBridge struct {
	dotID          string
	baseDir        string
	cfg            dto.MemoryConsolidationConfig
	clock          consolidate.Clock
	enqueuer       sessiondapp.HubMemoryEnqueuer
	snapshots      sessiondapp.ReplaySnapshotProvider
	jurisdiction   consolidate.JurisdictionChecker
	ledger         DispatchLedgerSource
	enqueueTimeout time.Duration
	onError        func(sourceKind dto.MemorySourceKind, sessionID string, err error)

	scheduler *consolidate.IdleScheduler

	mu      sync.Mutex
	stopped bool
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

// NewDotMemoryConsolidationBridge 构造 Dot 双源记忆收敛桥接器。
func NewDotMemoryConsolidationBridge(
	enqueuer sessiondapp.HubMemoryEnqueuer,
	snapshots sessiondapp.ReplaySnapshotProvider,
	opts DotMemoryConsolidationBridgeConfig,
) (*DotMemoryConsolidationBridge, error) {
	dotID := strings.TrimSpace(opts.DotID)
	if dotID == "" {
		return nil, errors.New("dot memory consolidation: dot_id is required")
	}
	baseDir := strings.TrimSpace(opts.BaseDir)
	if baseDir == "" && strings.TrimSpace(opts.DataRoot) != "" {
		baseDir = storememory.DotBaseDir(strings.TrimSpace(opts.DataRoot), dotID)
	}
	cfg := normalizeDotConsolidationConfig(opts.Config)
	clock := opts.Clock
	if clock == nil {
		clock = consolidate.RealClock{}
	}
	timeout := opts.EnqueueTimeout
	if timeout <= 0 {
		timeout = defaultDotMemoryEnqueueTimeout
	}

	ctx, cancel := context.WithCancel(context.Background())
	b := &DotMemoryConsolidationBridge{
		dotID:          dotID,
		baseDir:        baseDir,
		cfg:            cfg,
		clock:          clock,
		enqueuer:       enqueuer,
		snapshots:      snapshots,
		jurisdiction:   opts.Jurisdiction,
		ledger:         opts.Ledger,
		enqueueTimeout: timeout,
		onError:        opts.OnError,
		ctx:            ctx,
		cancel:         cancel,
	}
	b.scheduler = consolidate.NewIdleScheduler(cfg.IdleCooldown, clock, b.handleDotChatIdleExpired)
	return b, nil
}

func normalizeDotConsolidationConfig(cfg dto.MemoryConsolidationConfig) dto.MemoryConsolidationConfig {
	def := dto.DefaultMemoryConsolidationConfig()
	if cfg == (dto.MemoryConsolidationConfig{}) {
		return def
	}
	if cfg.IdleCooldown <= 0 {
		cfg.IdleCooldown = def.IdleCooldown
	}
	if cfg.CacheTTL <= 0 {
		cfg.CacheTTL = def.CacheTTL
	}
	if cfg.MaxConcurrentSlots < 1 {
		cfg.MaxConcurrentSlots = def.MaxConcurrentSlots
	}
	return cfg
}

// OnDotChatTurnCompleted 在 Dot 与用户的对话回合结束进入 idle 时登记 3 分钟热窗防抖定时器。
// 携带紧迫 ExpireAt = turnEnd + CacheTTL，使 dot_chat 在 dot:<dot_id> 优先队列中自然优先于 managed_worker。
func (b *DotMemoryConsolidationBridge) OnDotChatTurnCompleted(
	sessionID string,
	rightLine uint64,
	deltaText string,
) time.Time {
	if b == nil || !b.cfg.Enabled {
		return time.Time{}
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return time.Time{}
	}
	turnEnd := b.clock.Now().UTC()
	task := consolidate.ConsolidationTask{
		Scope:      storememory.ScopeDot,
		DotID:      b.dotID,
		BaseDir:    b.baseDir,
		SessionID:  sid,
		RightLine:  rightLine,
		ExpireAt:   turnEnd.Add(b.cfg.CacheTTL),
		DeltaText:  deltaText,
		SourceKind: dto.MemorySourceDotChat,
		EnqueuedAt: turnEnd,
	}
	return b.scheduler.OnTurnIdle(sid, task)
}

// OnDotChatComposerActivity 在冷却期内收到 Dot 输入框心跳时纯内存重置定时器（<500ns，零 I/O）。
func (b *DotMemoryConsolidationBridge) OnDotChatComposerActivity(sessionID string) (time.Time, bool) {
	if b == nil || sessionID == "" {
		return time.Time{}, false
	}
	return b.scheduler.OnComposerActivity(sessionID)
}

// OnDotChatTurnStarted 在 Dot 对话新回合开始时立即取消待触发的 3 分钟空闲定时器。
func (b *DotMemoryConsolidationBridge) OnDotChatTurnStarted(sessionID string) bool {
	if b == nil || sessionID == "" {
		return false
	}
	return b.scheduler.Cancel(sessionID)
}

// NextDotChatConsolidationAt 查询指定 Dot 会话下一次预计触发收敛的时间。
func (b *DotMemoryConsolidationBridge) NextDotChatConsolidationAt(sessionID string) (time.Time, bool) {
	if b == nil || sessionID == "" {
		return time.Time{}, false
	}
	return b.scheduler.NextConsolidationAt(sessionID)
}

// PendingDotChatCount 返回当前等待触发的 dot_chat 防抖定时器数量。
func (b *DotMemoryConsolidationBridge) PendingDotChatCount() int {
	if b == nil {
		return 0
	}
	return b.scheduler.PendingCount()
}

// EnqueueManagedWorkerDeliveries 将受本 Dot 管辖的 Worker 已收敛 L1 增量与最终交付摘要
// 投递至 dot:<dot_id> 队列（Source 2: managed_worker）。
//
// 硬不变式：
//  1. 必须通过管辖权校验（JurisdictionChecker 和/或本 Dot 派工账本），越权返回 consolidate.ErrNotInJurisdiction；
//  2. 绝不读取 Worker 原始对话，强制 ReplaySnapshot=nil、DeltaText=""；
//  3. 强制 ExpireAt 为零值，在 dot:<dot_id> 队列中自然让位给带紧迫 TTL 的 dot_chat。
func (b *DotMemoryConsolidationBridge) EnqueueManagedWorkerDeliveries(
	ctx context.Context,
	deliveries []contracthub.MemoryWorkerDelivery,
) (contracthub.MemoryEnqueueResponse, error) {
	if b == nil {
		return contracthub.MemoryEnqueueResponse{}, errors.New("dot memory consolidation: bridge is nil")
	}
	if !b.cfg.Enabled {
		return contracthub.MemoryEnqueueResponse{Accepted: false, Reason: "disabled"}, nil
	}
	if b.enqueuer == nil {
		return contracthub.MemoryEnqueueResponse{}, errors.New("dot memory consolidation: enqueuer not configured")
	}
	if len(deliveries) == 0 {
		return contracthub.MemoryEnqueueResponse{Accepted: false, Reason: "no_worker_deliveries"}, nil
	}
	if b.jurisdiction == nil && b.ledger == nil {
		return contracthub.MemoryEnqueueResponse{}, fmt.Errorf("%w: no jurisdiction checker or dispatch ledger configured for dot %s",
			consolidate.ErrNotInJurisdiction, b.dotID)
	}
	if ctx == nil {
		ctx = context.Background()
	}

	var ledgerRecords []dto.TaskDispatchKVView
	if b.ledger != nil {
		var err error
		ledgerRecords, err = b.ledger.DispatchRecords(ctx)
		if err != nil {
			return contracthub.MemoryEnqueueResponse{}, fmt.Errorf("dot memory consolidation: load dispatch ledger: %w", err)
		}
	}

	sanitized := make([]contracthub.MemoryWorkerDelivery, 0, len(deliveries))
	for _, raw := range deliveries {
		del := contracthub.MemoryWorkerDelivery{
			ProjectID: strings.TrimSpace(raw.ProjectID),
			SessionID: strings.TrimSpace(raw.SessionID),
			LineFrom:  raw.LineFrom,
			LineTo:    raw.LineTo,
			Summary:   strings.TrimSpace(raw.Summary),
		}
		if len(raw.EntryIDs) > 0 {
			del.EntryIDs = append([]string(nil), raw.EntryIDs...)
		}
		if del.SessionID == "" {
			return contracthub.MemoryEnqueueResponse{}, fmt.Errorf("%w: empty worker session_id", consolidate.ErrNotInJurisdiction)
		}

		// 若装配了派工账本，校验该 Worker 确实属于本 Dot 管辖并可补齐交付摘要。
		if b.ledger != nil {
			record, worker, found := findLedgerWorker(ledgerRecords, del.SessionID)
			if !found || strings.TrimSpace(record.OwnerDotID) != b.dotID {
				return contracthub.MemoryEnqueueResponse{}, fmt.Errorf("%w: worker %s not in dot %s dispatch ledger",
					consolidate.ErrNotInJurisdiction, del.SessionID, b.dotID)
			}
			wsID := strings.TrimSpace(worker.TargetWorkspaceID)
			if del.ProjectID == "" {
				del.ProjectID = wsID
			} else if wsID != "" && del.ProjectID != wsID {
				return contracthub.MemoryEnqueueResponse{}, fmt.Errorf("%w: worker %s workspace mismatch (%s != %s)",
					consolidate.ErrNotInJurisdiction, del.SessionID, del.ProjectID, wsID)
			}
			if del.Summary == "" {
				del.Summary = strings.TrimSpace(record.InstructionSummary)
			}
		}

		// 若装配了 Hub 侧管辖权校验器，执行权威鉴权（红线 2）。
		if b.jurisdiction != nil {
			if err := b.jurisdiction.AuthorizeWorkerForDot(ctx, b.dotID, del.ProjectID, del.SessionID); err != nil {
				if errors.Is(err, consolidate.ErrNotInJurisdiction) {
					return contracthub.MemoryEnqueueResponse{}, err
				}
				return contracthub.MemoryEnqueueResponse{}, fmt.Errorf("%w: %v", consolidate.ErrNotInJurisdiction, err)
			}
		}

		sanitized = append(sanitized, del)
	}

	req := contracthub.MemoryEnqueueRequest{
		Scope:            storememory.ScopeDot,
		DotID:            b.dotID,
		BaseDir:          b.baseDir,
		SourceKind:       dto.MemorySourceManagedWorker,
		WorkerDeliveries: sanitized,
		// 严禁透传 Worker 原文或热快照，且不设紧迫 TTL（让位给 dot_chat）。
		ReplaySnapshot: nil,
		DeltaText:      "",
		ExpireAt:       time.Time{},
	}
	return b.enqueuer.Enqueue(ctx, req)
}

// EnqueueLedgerWorkerDelivery 从本 Dot 派工账本定位已管辖 Worker 的交付元信息，
// 结合其已收敛的 L1 增量摘要与条目 ID 投递至 dot:<dot_id> 队列（绝不读取 Worker 原始对话）。
func (b *DotMemoryConsolidationBridge) EnqueueLedgerWorkerDelivery(
	ctx context.Context,
	workerSessionID string,
	lineFrom, lineTo uint64,
	l1DeltaSummary string,
	entryIDs []string,
) (contracthub.MemoryEnqueueResponse, error) {
	if b == nil {
		return contracthub.MemoryEnqueueResponse{}, errors.New("dot memory consolidation: bridge is nil")
	}
	if b.ledger == nil {
		return contracthub.MemoryEnqueueResponse{}, fmt.Errorf("%w: dispatch ledger not configured for dot %s",
			consolidate.ErrNotInJurisdiction, b.dotID)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	records, err := b.ledger.DispatchRecords(ctx)
	if err != nil {
		return contracthub.MemoryEnqueueResponse{}, fmt.Errorf("dot memory consolidation: load dispatch ledger: %w", err)
	}
	record, worker, found := findLedgerWorker(records, workerSessionID)
	if !found || strings.TrimSpace(record.OwnerDotID) != b.dotID {
		return contracthub.MemoryEnqueueResponse{}, fmt.Errorf("%w: worker %s not in dot %s dispatch ledger",
			consolidate.ErrNotInJurisdiction, strings.TrimSpace(workerSessionID), b.dotID)
	}

	summaryParts := make([]string, 0, 2)
	if inst := strings.TrimSpace(record.InstructionSummary); inst != "" {
		summaryParts = append(summaryParts, "dispatch: "+inst)
	}
	if delta := strings.TrimSpace(l1DeltaSummary); delta != "" {
		summaryParts = append(summaryParts, delta)
	}

	return b.EnqueueManagedWorkerDeliveries(ctx, []contracthub.MemoryWorkerDelivery{{
		ProjectID: strings.TrimSpace(worker.TargetWorkspaceID),
		SessionID: strings.TrimSpace(worker.WorkerSessionID),
		LineFrom:  lineFrom,
		LineTo:    lineTo,
		Summary:   strings.Join(summaryParts, "\n"),
		EntryIDs:  entryIDs,
	}})
}

// Stop 优雅停止所有待触发的 dot_chat 定时器，并等待在途异步入队 goroutine 退出。
func (b *DotMemoryConsolidationBridge) Stop() {
	if b == nil {
		return
	}
	b.mu.Lock()
	if b.stopped {
		b.mu.Unlock()
		return
	}
	b.stopped = true
	b.mu.Unlock()

	b.scheduler.Stop()
	b.cancel()
	b.wg.Wait()
}

func (b *DotMemoryConsolidationBridge) handleDotChatIdleExpired(_ string, task consolidate.ConsolidationTask) {
	b.mu.Lock()
	if b.stopped {
		b.mu.Unlock()
		return
	}
	b.wg.Add(1)
	b.mu.Unlock()

	go func() {
		defer b.wg.Done()
		b.dispatchDotChatWarmEnqueue(task)
	}()
}

func (b *DotMemoryConsolidationBridge) dispatchDotChatWarmEnqueue(task consolidate.ConsolidationTask) {
	if b.enqueuer == nil {
		return
	}
	ctx, cancel := context.WithTimeout(b.ctx, b.enqueueTimeout)
	defer cancel()

	var (
		snapshotCopy  []byte
		tokenEstimate int
	)
	if b.snapshots != nil {
		snap, err := b.snapshots.SnapshotReplayHistory(ctx, task.SessionID)
		if err != nil {
			if b.onError != nil {
				b.onError(dto.MemorySourceDotChat, task.SessionID, err)
			}
			if ctx.Err() != nil {
				return
			}
		} else {
			if len(snap.Data) > 0 {
				snapshotCopy = make([]byte, len(snap.Data))
				copy(snapshotCopy, snap.Data)
			}
			tokenEstimate = snap.TokenEstimate
		}
	}

	req := contracthub.MemoryEnqueueRequest{
		Scope:          storememory.ScopeDot,
		DotID:          b.dotID,
		BaseDir:        b.baseDir,
		SessionID:      task.SessionID,
		RightLine:      task.RightLine,
		TokenEstimate:  tokenEstimate,
		ExpireAt:       task.ExpireAt,
		DeltaText:      task.DeltaText,
		ReplaySnapshot: snapshotCopy,
		SourceKind:     dto.MemorySourceDotChat,
	}

	if _, err := b.enqueuer.Enqueue(ctx, req); err != nil && b.onError != nil {
		b.onError(dto.MemorySourceDotChat, task.SessionID, err)
	}
}
