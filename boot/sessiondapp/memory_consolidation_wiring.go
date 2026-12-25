package sessiondapp

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/kernel/memory/consolidate"
	storememory "github.com/RedHuang-0622/seelex/store/memory"
)

const defaultMemoryEnqueueTimeout = 10 * time.Second

// HubMemoryEnqueuer 是 sessiondapp / dotsessiondapp 向 Hub 投递 memory.enqueue 的消费者窄端口。
type HubMemoryEnqueuer interface {
	Enqueue(ctx context.Context, req contracthub.MemoryEnqueueRequest) (contracthub.MemoryEnqueueResponse, error)
}

// ReplaySnapshot 表示只读的会话 ReplayHistory 快照及其 token 估算值。
// 快照由提供方以只读方式生成，绝不修改主会话的 WorkingHistory 或 prefix_key。
type ReplaySnapshot struct {
	Data          []byte
	TokenEstimate int
}

// ReplaySnapshotProvider 提供主会话的只读 ReplayHistory 快照（供 3 分钟热缓存重放透传）。
// 实现必须保证只读语义：严禁修改 WorkingHistory、transcript 或 prefix_key。
type ReplaySnapshotProvider interface {
	SnapshotReplayHistory(ctx context.Context, sessionID string) (ReplaySnapshot, error)
}

// MemoryConsolidationBridgeConfig 是 MemoryConsolidationBridge 的装配参数。
type MemoryConsolidationBridgeConfig struct {
	Config         dto.MemoryConsolidationConfig
	Clock          consolidate.Clock
	EnqueueTimeout time.Duration
	OnError        func(sessionID string, err error)
}

// MemoryConsolidationBridge 桥接 sessiond 回合生命周期、输入框交互心跳与 3 分钟热缓存记忆收敛：
//   - OnTurnCompleted：启动 3 分钟（可配置）空闲防抖定时器，记录 ExpireAt = turnEnd + CacheTTL；
//   - OnComposerActivity：纯内存 <500ns 零磁盘 I/O 重置倒计时；
//   - OnTurnStarted：新回合开始时立即取消待触发定时器；
//   - 到期后异步采集只读 ReplayHistory 快照并调用 HubMemoryEnqueuer.Enqueue，
//     全程不阻塞主会话、不修改 WorkingHistory 与 prefix_key。
type MemoryConsolidationBridge struct {
	cfg            dto.MemoryConsolidationConfig
	clock          consolidate.Clock
	enqueuer       HubMemoryEnqueuer
	snapshots      ReplaySnapshotProvider
	enqueueTimeout time.Duration
	onError        func(sessionID string, err error)

	scheduler *consolidate.IdleScheduler

	mu      sync.Mutex
	stopped bool
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

// NewMemoryConsolidationBridge 构造 sessiond 侧的 3 分钟热缓存记忆收敛桥接器。
func NewMemoryConsolidationBridge(
	enqueuer HubMemoryEnqueuer,
	snapshots ReplaySnapshotProvider,
	opts MemoryConsolidationBridgeConfig,
) *MemoryConsolidationBridge {
	cfg := normalizeConsolidationConfig(opts.Config)
	clock := opts.Clock
	if clock == nil {
		clock = consolidate.RealClock{}
	}
	timeout := opts.EnqueueTimeout
	if timeout <= 0 {
		timeout = defaultMemoryEnqueueTimeout
	}

	ctx, cancel := context.WithCancel(context.Background())
	b := &MemoryConsolidationBridge{
		cfg:            cfg,
		clock:          clock,
		enqueuer:       enqueuer,
		snapshots:      snapshots,
		enqueueTimeout: timeout,
		onError:        opts.OnError,
		ctx:            ctx,
		cancel:         cancel,
	}
	b.scheduler = consolidate.NewIdleScheduler(cfg.IdleCooldown, clock, b.handleIdleExpired)
	return b
}

func normalizeConsolidationConfig(cfg dto.MemoryConsolidationConfig) dto.MemoryConsolidationConfig {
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

// OnTurnCompleted 在主会话回合终态进入 idle 时调用，登记 3 分钟防抖定时器。
// 本方法只做纯内存登记与 ExpireAt = turnEnd + CacheTTL 计算，不执行任何快照拷贝或网络 I/O。
func (b *MemoryConsolidationBridge) OnTurnCompleted(
	sessionID, projectID, baseDir string,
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
		ProjectID:  strings.TrimSpace(projectID),
		BaseDir:    strings.TrimSpace(baseDir),
		Scope:      storememory.ScopeProject,
		SessionID:  sid,
		RightLine:  rightLine,
		ExpireAt:   turnEnd.Add(b.cfg.CacheTTL),
		DeltaText:  deltaText,
		SourceKind: dto.MemorySourceSession,
		EnqueuedAt: turnEnd,
	}
	return b.scheduler.OnTurnIdle(sid, task)
}

// OnComposerActivity 在冷却期内收到前端输入框心跳时重置定时器。
// 纯内存热路径：零磁盘 I/O、零堆分配、目标延迟 < 500ns。
func (b *MemoryConsolidationBridge) OnComposerActivity(sessionID string) (time.Time, bool) {
	if b == nil || sessionID == "" {
		return time.Time{}, false
	}
	return b.scheduler.OnComposerActivity(sessionID)
}

// OnTurnStarted 在新回合开始时立即取消待触发的 3 分钟空闲定时器。
func (b *MemoryConsolidationBridge) OnTurnStarted(sessionID string) bool {
	if b == nil || sessionID == "" {
		return false
	}
	return b.scheduler.Cancel(sessionID)
}

// NextConsolidationAt 查询指定会话下一次预计触发收敛的时间。
func (b *MemoryConsolidationBridge) NextConsolidationAt(sessionID string) (time.Time, bool) {
	if b == nil || sessionID == "" {
		return time.Time{}, false
	}
	return b.scheduler.NextConsolidationAt(sessionID)
}

// PendingCount 返回当前等待触发的防抖定时器数量。
func (b *MemoryConsolidationBridge) PendingCount() int {
	if b == nil {
		return 0
	}
	return b.scheduler.PendingCount()
}

// Stop 优雅停止所有待触发定时器，取消并等待在途异步入队 goroutine 退出。
func (b *MemoryConsolidationBridge) Stop() {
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

func (b *MemoryConsolidationBridge) handleIdleExpired(_ string, task consolidate.ConsolidationTask) {
	b.mu.Lock()
	if b.stopped {
		b.mu.Unlock()
		return
	}
	b.wg.Add(1)
	b.mu.Unlock()

	go func() {
		defer b.wg.Done()
		b.dispatchWarmEnqueue(task)
	}()
}

func (b *MemoryConsolidationBridge) dispatchWarmEnqueue(task consolidate.ConsolidationTask) {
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
				b.onError(task.SessionID, err)
			}
			if ctx.Err() != nil {
				return
			}
		} else {
			if len(snap.Data) > 0 {
				// 防御性只读拷贝：确保后续序列化或传输绝不回写调用方缓冲区。
				snapshotCopy = make([]byte, len(snap.Data))
				copy(snapshotCopy, snap.Data)
			}
			tokenEstimate = snap.TokenEstimate
		}
	}

	req := contracthub.MemoryEnqueueRequest{
		ProjectID:      task.ProjectID,
		BaseDir:        task.BaseDir,
		Scope:          storememory.ScopeProject,
		SessionID:      task.SessionID,
		RightLine:      task.RightLine,
		TokenEstimate:  tokenEstimate,
		ExpireAt:       task.ExpireAt,
		DeltaText:      task.DeltaText,
		ReplaySnapshot: snapshotCopy,
		SourceKind:     dto.MemorySourceSession,
	}

	if _, err := b.enqueuer.Enqueue(ctx, req); err != nil && b.onError != nil {
		b.onError(task.SessionID, err)
	}
}
