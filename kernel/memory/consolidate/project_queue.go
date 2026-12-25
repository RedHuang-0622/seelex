package consolidate

import (
	"container/heap"
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store/memory"
)

const (
	cacheHitDiscountAlpha = 0.1
	noDeadlineRemainSec   = 3600.0
	minExtractDurationSec = 3.0
	maxExtractDurationSec = 15.0
)

// EstimateDurationSec 根据上下文 token 数估算单次前缀重放推理耗时 Δ(L_i)（秒，范围 [3, 15]）。
func EstimateDurationSec(tokens int) float64 {
	if tokens <= 0 {
		return minExtractDurationSec
	}
	d := minExtractDurationSec + float64(tokens)/15000.0
	if d > maxExtractDurationSec {
		return maxExtractDurationSec
	}
	return d
}

// EstimateDuration 返回估算耗时的 time.Duration 表达。
func EstimateDuration(tokens int) time.Duration {
	return time.Duration(EstimateDurationSec(tokens) * float64(time.Second))
}

// EDFPriorityScore 计算 EDF × cμ 优先级公式（memory-system-v2.md §1.3.2 公式 ②）：
//
//	P_i(t) = ((1 - α) * L_i) / (Δ(L_i) * max(T_expire,i - t, 1))
//
// 无紧迫 TTL（expireAt 为零值，如 managed_worker 增量）时按 3600s 剩余寿命计算，
// 保证携带热缓存 TTL 的对话任务（如 dot_chat）自动优先于后台交付增量。
func EDFPriorityScore(tokens int, expireAt, now time.Time) float64 {
	l := float64(tokens)
	if l < 1 {
		l = 1
	}
	delta := EstimateDurationSec(tokens)
	remain := noDeadlineRemainSec
	if !expireAt.IsZero() {
		remain = expireAt.Sub(now).Seconds()
		if remain < 1.0 {
			remain = 1.0
		}
	}
	return ((1.0 - cacheHitDiscountAlpha) * l) / (delta * remain)
}

// ComputeLittleConcurrencyCap 按 Little's Law（公式 ⑦）计算全局最大并发槽：
//
//	C_max = min(C_cfg, ceil(lambda_budget * avgDur))
func ComputeLittleConcurrencyCap(cfgMax int, rpmBudgetPerSec, avgDurSec float64) int {
	if cfgMax < 1 {
		cfgMax = 1
	}
	if rpmBudgetPerSec <= 0 || avgDurSec <= 0 {
		return cfgMax
	}
	littleCap := int(math.Ceil(rpmBudgetPerSec * avgDurSec))
	if littleCap < 1 {
		littleCap = 1
	}
	if littleCap < cfgMax {
		return littleCap
	}
	return cfgMax
}

// QueueKey 返回分区队列的规范化键（project:<pid> / dot:<dot_id> / global）。
func QueueKey(scope, projectID, dotID string) string {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case memory.ScopeDot:
		return "dot:" + strings.TrimSpace(dotID)
	case memory.ScopeGlobal:
		return "global"
	default:
		return "project:" + strings.TrimSpace(projectID)
	}
}

type edfHeapItem struct {
	task    ConsolidationTask
	heapIdx int
}

type edfMaxHeap struct {
	items    []*edfHeapItem
	evalTime time.Time
}

func (h edfMaxHeap) Len() int { return len(h.items) }

func (h edfMaxHeap) Less(i, j int) bool {
	si := EDFPriorityScore(h.items[i].task.TokenEstimate, h.items[i].task.ExpireAt, h.evalTime)
	sj := EDFPriorityScore(h.items[j].task.TokenEstimate, h.items[j].task.ExpireAt, h.evalTime)
	if si != sj {
		return si > sj // 最大堆：高优先级先出队
	}
	if !h.items[i].task.EnqueuedAt.Equal(h.items[j].task.EnqueuedAt) {
		return h.items[i].task.EnqueuedAt.Before(h.items[j].task.EnqueuedAt)
	}
	return h.items[i].task.SessionID < h.items[j].task.SessionID
}

func (h edfMaxHeap) Swap(i, j int) {
	h.items[i], h.items[j] = h.items[j], h.items[i]
	h.items[i].heapIdx = i
	h.items[j].heapIdx = j
}

func (h *edfMaxHeap) Push(x any) {
	item := x.(*edfHeapItem)
	item.heapIdx = len(h.items)
	h.items = append(h.items, item)
}

func (h *edfMaxHeap) Pop() any {
	n := len(h.items)
	item := h.items[n-1]
	h.items[n-1] = nil
	item.heapIdx = -1
	h.items = h.items[:n-1]
	return item
}

// EDFTaskQueue 是单分区 EDF×cμ 最大堆 + AoI 同会话队内合并优先队列（非并发安全，由调用方加锁）。
type EDFTaskQueue struct {
	heap      edfMaxHeap
	bySession map[string]*edfHeapItem
	free      []*edfHeapItem
	coalesced uint64
}

// NewEDFTaskQueue 构造单分区 EDF×cμ 优先队列。
func NewEDFTaskQueue() *EDFTaskQueue {
	return &EDFTaskQueue{
		bySession: make(map[string]*edfHeapItem),
	}
}

// Enqueue 入队一条任务；若同 session_id 已在队内则执行 AoI 覆盖合并
// （保留原 LeftLine，更新 RightLine = max，最新 ReplaySnapshot / ExpireAt / TokenEstimate，并 heap.Fix）。
func (q *EDFTaskQueue) Enqueue(task ConsolidationTask, now time.Time) (coalesced bool, depth int) {
	if task.EnqueuedAt.IsZero() {
		task.EnqueuedAt = now
	}
	q.heap.evalTime = now

	if sid := strings.TrimSpace(task.SessionID); sid != "" {
		if existing, ok := q.bySession[sid]; ok {
			if task.RightLine > existing.task.RightLine {
				existing.task.RightLine = task.RightLine
			}
			if task.ReplaySnapshot != nil {
				existing.task.ReplaySnapshot = task.ReplaySnapshot
			}
			if !task.ExpireAt.IsZero() {
				existing.task.ExpireAt = task.ExpireAt
			}
			if task.TokenEstimate > 0 {
				existing.task.TokenEstimate = task.TokenEstimate
			}
			if trimmed := strings.TrimSpace(task.DeltaText); trimmed != "" {
				if existing.task.DeltaText == "" {
					existing.task.DeltaText = trimmed
				} else if existing.task.DeltaText != trimmed {
					existing.task.DeltaText = existing.task.DeltaText + "\n" + trimmed
				}
			}
			if len(task.WorkerDeliveries) > 0 {
				existing.task.WorkerDeliveries = append(existing.task.WorkerDeliveries, task.WorkerDeliveries...)
			}
			q.coalesced++
			heap.Fix(&q.heap, existing.heapIdx)
			return true, q.heap.Len()
		}
		item := q.allocItem(task)
		heap.Push(&q.heap, item)
		q.bySession[sid] = item
		return false, q.heap.Len()
	}

	item := q.allocItem(task)
	heap.Push(&q.heap, item)
	return false, q.heap.Len()
}

func (q *EDFTaskQueue) allocItem(task ConsolidationTask) *edfHeapItem {
	if n := len(q.free); n > 0 {
		item := q.free[n-1]
		q.free[n-1] = nil
		q.free = q.free[:n-1]
		item.task = task
		item.heapIdx = -1
		return item
	}
	return &edfHeapItem{task: task}
}

// Pop 弹出当前时刻 EDF×cμ 优先级最高的任务（O(log N)，目标 < 1 μs）。
func (q *EDFTaskQueue) Pop(now time.Time) (ConsolidationTask, bool) {
	if q.heap.Len() == 0 {
		return ConsolidationTask{}, false
	}
	q.heap.evalTime = now
	item := heap.Pop(&q.heap).(*edfHeapItem)
	task := item.task
	if sid := strings.TrimSpace(task.SessionID); sid != "" {
		if cur, ok := q.bySession[sid]; ok && cur == item {
			delete(q.bySession, sid)
		}
	}
	item.task = ConsolidationTask{}
	if len(q.free) < 128 {
		q.free = append(q.free, item)
	}
	return task, true
}

// Len 返回当前排队任务数。
func (q *EDFTaskQueue) Len() int { return q.heap.Len() }

// CoalescedCount 返回累计 AoI 合并次数。
func (q *EDFTaskQueue) CoalescedCount() uint64 { return q.coalesced }

// TaskHandler 是分区队列出队后的任务执行函数。
type TaskHandler func(ctx context.Context, task ConsolidationTask) (dto.MemoryConsolidationReport, error)

type partitionQueue struct {
	key    string
	edf    *EDFTaskQueue
	active bool
	paused bool
}

// QueueManager 管理全部 project:<pid> 与 dot:<dot_id> 分区单写者优先队列，
// 跨分区并发受 Little's Law 信号量 C_max 约束，支持暂停/恢复与状态快照观测。
type QueueManager struct {
	mu         sync.Mutex
	partitions map[string]*partitionQueue
	sem        chan struct{}
	maxSlots   int
	activeRuns int
	handler    TaskHandler
	clock      Clock
	ctx        context.Context
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	running    bool
	lastRun    *dto.MemoryConsolidationReport
	lastError  string
	l2StatsFn  func() dto.MemoryL2DedupeStats
	daemonPID  int
}

// NewQueueManager 构造分区单写者队列管理器。
func NewQueueManager(maxConcurrentSlots int, handler TaskHandler, clock Clock) *QueueManager {
	if maxConcurrentSlots < 1 {
		maxConcurrentSlots = 1
	}
	if clock == nil {
		clock = RealClock{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &QueueManager{
		partitions: make(map[string]*partitionQueue),
		sem:        make(chan struct{}, maxConcurrentSlots),
		maxSlots:   maxConcurrentSlots,
		handler:    handler,
		clock:      clock,
		ctx:        ctx,
		cancel:     cancel,
		running:    true,
	}
}

// SetL2StatsProvider 绑定 L2 FIFO 队列去重统计回调，供 Status() 聚合输出。
func (m *QueueManager) SetL2StatsProvider(fn func() dto.MemoryL2DedupeStats) {
	m.mu.Lock()
	m.l2StatsFn = fn
	m.mu.Unlock()
}

// SetDaemonPID 设置 memoryd 进程 PID（供状态观测展示）。
func (m *QueueManager) SetDaemonPID(pid int) {
	m.mu.Lock()
	m.daemonPID = pid
	m.mu.Unlock()
}

// Enqueue 将任务投递到对应分区队列（project:<pid> 或 dot:<dot_id>），
// 同会话自动 AoI 合并；若该分区空闲且未暂停，立即拉起单写者消费协程。
func (m *QueueManager) Enqueue(task ConsolidationTask) (queueKey string, coalesced bool, depth int) {
	key := QueueKey(task.Scope, task.ProjectID, task.DotID)
	now := m.clock.Now().UTC()

	m.mu.Lock()
	defer m.mu.Unlock()

	pq := m.getOrCreatePartitionLocked(key)
	coalesced, depth = pq.edf.Enqueue(task, now)

	if m.running && !pq.paused && !pq.active && m.handler != nil {
		pq.active = true
		m.wg.Add(1)
		go m.runPartition(pq)
	}
	return key, coalesced, depth
}

// Pause 暂停指定分区队列的出队调度（仍允许入队缓冲）。
func (m *QueueManager) Pause(scopeKey string) {
	m.mu.Lock()
	pq := m.getOrCreatePartitionLocked(scopeKey)
	pq.paused = true
	m.mu.Unlock()
}

// Resume 恢复指定分区队列的出队调度；若队内已有待办任务则立即拉起消费。
func (m *QueueManager) Resume(scopeKey string) {
	m.mu.Lock()
	pq := m.getOrCreatePartitionLocked(scopeKey)
	pq.paused = false
	if m.running && !pq.active && pq.edf.Len() > 0 && m.handler != nil {
		pq.active = true
		m.wg.Add(1)
		go m.runPartition(pq)
	}
	m.mu.Unlock()
}

// IsPaused 查询分区队列是否处于暂停状态。
func (m *QueueManager) IsPaused(scopeKey string) bool {
	m.mu.Lock()
	pq, ok := m.partitions[scopeKey]
	paused := ok && pq.paused
	m.mu.Unlock()
	return paused
}

// Status 返回当前队列深度、并发槽占用、暂停域与 L2 去重统计快照。
func (m *QueueManager) Status() dto.MemoryConsolidationStatus {
	m.mu.Lock()
	defer m.mu.Unlock()

	queues := make([]dto.MemoryQueueDepth, 0, len(m.partitions))
	var paused []string
	for _, pq := range m.partitions {
		queues = append(queues, dto.MemoryQueueDepth{
			QueueKey:  pq.key,
			Pending:   pq.edf.Len(),
			Coalesced: pq.edf.CoalescedCount(),
			Active:    pq.active,
		})
		if pq.paused {
			paused = append(paused, pq.key)
		}
	}
	sort.Slice(queues, func(i, j int) bool { return queues[i].QueueKey < queues[j].QueueKey })
	sort.Strings(paused)

	var lastRunCopy *dto.MemoryConsolidationReport
	if m.lastRun != nil {
		cp := *m.lastRun
		lastRunCopy = &cp
	}
	var l2Stats dto.MemoryL2DedupeStats
	if m.l2StatsFn != nil {
		l2Stats = m.l2StatsFn()
	}

	return dto.MemoryConsolidationStatus{
		Running:            m.running,
		DaemonPID:          m.daemonPID,
		ActiveRuns:         m.activeRuns,
		MaxConcurrentSlots: m.maxSlots,
		Queues:             queues,
		PausedScopes:       paused,
		LastRun:            lastRunCopy,
		LastError:          m.lastError,
		L2Dedupe:           l2Stats,
		UpdatedAt:          m.clock.Now().UTC(),
	}
}

// Shutdown 停止接受新调度并等待在途任务在 ctx 超时前结束。
func (m *QueueManager) Shutdown(ctx context.Context) error {
	m.mu.Lock()
	m.running = false
	m.cancel()
	m.mu.Unlock()

	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("consolidate: queue manager shutdown timed out: %w", ctx.Err())
	}
}

func (m *QueueManager) getOrCreatePartitionLocked(key string) *partitionQueue {
	pq, ok := m.partitions[key]
	if !ok {
		pq = &partitionQueue{
			key: key,
			edf: NewEDFTaskQueue(),
		}
		m.partitions[key] = pq
	}
	return pq
}

func (m *QueueManager) runPartition(pq *partitionQueue) {
	defer m.wg.Done()

	for {
		m.mu.Lock()
		if !m.running || pq.paused || pq.edf.Len() == 0 {
			pq.active = false
			m.mu.Unlock()
			return
		}
		now := m.clock.Now().UTC()
		task, ok := pq.edf.Pop(now)
		m.mu.Unlock()
		if !ok {
			m.mu.Lock()
			pq.active = false
			m.mu.Unlock()
			return
		}

		// Little's Law 全局并发槽保护。
		select {
		case m.sem <- struct{}{}:
		case <-m.ctx.Done():
			m.mu.Lock()
			pq.active = false
			m.mu.Unlock()
			return
		}

		m.mu.Lock()
		m.activeRuns++
		m.mu.Unlock()

		// 超窗自动降级：若出队后预计耗时将超过热缓存 TTL，清空 ReplaySnapshot 降级为增量摘要。
		nowRun := m.clock.Now().UTC()
		if len(task.ReplaySnapshot) > 0 && !task.ExpireAt.IsZero() &&
			nowRun.Add(EstimateDuration(task.TokenEstimate)).After(task.ExpireAt) {
			task.ReplaySnapshot = nil
		}

		report, err := m.handler(m.ctx, task)

		m.mu.Lock()
		m.activeRuns--
		if err != nil {
			m.lastError = err.Error()
		} else if report.ConsolidationID != "" {
			cp := report
			m.lastRun = &cp
			m.lastError = ""
		}
		m.mu.Unlock()

		<-m.sem
	}
}
