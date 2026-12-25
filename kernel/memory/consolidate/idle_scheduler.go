package consolidate

import (
	"sync"
	"time"
)

const defaultIdleCooldown = 180 * time.Second

// IdleTriggerFn 是 3 分钟空闲防抖到期后的回调（通常投递至 memoryd 项目优先队列）。
type IdleTriggerFn func(key string, task ConsolidationTask)

type idleEntry struct {
	timer        *time.Timer
	task         ConsolidationTask
	lastActivity time.Time
	nextFireAt   time.Time
	cancelled    bool
}

// IdleScheduler 实现回合结束后的 3 分钟（可配置）空闲防抖调度器：
//   - OnTurnIdle(key, task)：启动/重置倒计时，到期触发热缓存重放；
//   - OnComposerActivity(key)：输入框交互心跳，纯内存 <500ns 零磁盘 I/O 重置定时器；
//   - Cancel(key)：新回合开始时立即取消待触发定时器。
type IdleScheduler struct {
	mu        sync.Mutex
	cooldown  time.Duration
	clock     Clock
	onTrigger IdleTriggerFn
	entries   map[string]*idleEntry
	stopped   bool
}

// NewIdleScheduler 构造空闲防抖调度器（cooldown <= 0 时默认 180s）。
func NewIdleScheduler(cooldown time.Duration, clock Clock, onTrigger IdleTriggerFn) *IdleScheduler {
	if cooldown <= 0 {
		cooldown = defaultIdleCooldown
	}
	if clock == nil {
		clock = RealClock{}
	}
	return &IdleScheduler{
		cooldown:  cooldown,
		clock:     clock,
		onTrigger: onTrigger,
		entries:   make(map[string]*idleEntry),
	}
}

// OnTurnIdle 在回合进入 idle 时登记任务并启动冷却定时器；
// 若同 key 已有待触发定时器，则原子替换任务并重置冷却期。
func (s *IdleScheduler) OnTurnIdle(key string, task ConsolidationTask) time.Time {
	nowWall := time.Now()
	next := s.clock.Now().Add(s.cooldown)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return time.Time{}
	}

	if existing, ok := s.entries[key]; ok && !existing.cancelled {
		existing.task = task
		existing.lastActivity = nowWall
		existing.nextFireAt = next
		existing.timer.Reset(s.cooldown)
		return next
	}

	entry := &idleEntry{
		task:         task,
		lastActivity: nowWall,
		nextFireAt:   next,
	}
	entry.timer = time.AfterFunc(s.cooldown, func() {
		s.fire(key, entry)
	})
	s.entries[key] = entry
	return next
}

// OnComposerActivity 在冷却期内收到前端输入框心跳时重置定时器。
// 纯内存热路径：零磁盘 I/O、零堆分配、目标延迟 < 500ns。
func (s *IdleScheduler) OnComposerActivity(key string) (time.Time, bool) {
	s.mu.Lock()
	entry, ok := s.entries[key]
	if !ok || entry.cancelled || s.stopped {
		s.mu.Unlock()
		return time.Time{}, false
	}
	entry.lastActivity = time.Now()
	next := s.clock.Now().Add(s.cooldown)
	entry.nextFireAt = next
	entry.timer.Reset(s.cooldown)
	s.mu.Unlock()
	return next, true
}

// Cancel 在新回合开始或会话关闭时取消待触发的空闲定时器。
func (s *IdleScheduler) Cancel(key string) bool {
	s.mu.Lock()
	entry, ok := s.entries[key]
	if !ok {
		s.mu.Unlock()
		return false
	}
	entry.cancelled = true
	entry.timer.Stop()
	delete(s.entries, key)
	s.mu.Unlock()
	return true
}

// NextConsolidationAt 查询指定 key 下一次预计触发收敛的时间。
func (s *IdleScheduler) NextConsolidationAt(key string) (time.Time, bool) {
	s.mu.Lock()
	entry, ok := s.entries[key]
	if !ok || entry.cancelled {
		s.mu.Unlock()
		return time.Time{}, false
	}
	next := entry.nextFireAt
	s.mu.Unlock()
	return next, true
}

// PendingCount 返回当前等待触发的定时器数量。
func (s *IdleScheduler) PendingCount() int {
	s.mu.Lock()
	n := len(s.entries)
	s.mu.Unlock()
	return n
}

// Stop 停止所有待触发定时器（进程优雅关闭时调用）。
func (s *IdleScheduler) Stop() {
	s.mu.Lock()
	s.stopped = true
	for key, entry := range s.entries {
		entry.cancelled = true
		entry.timer.Stop()
		delete(s.entries, key)
	}
	s.mu.Unlock()
}

func (s *IdleScheduler) fire(key string, entry *idleEntry) {
	s.mu.Lock()
	if s.stopped || entry.cancelled || s.entries[key] != entry {
		s.mu.Unlock()
		return
	}
	// 防 Reset 与 AfterFunc 并发竞态：若刚收到心跳重置，则本次回调为过期触发，直接跳过。
	tolerance := s.cooldown / 10
	if tolerance > 2*time.Millisecond {
		tolerance = 2 * time.Millisecond
	}
	if time.Since(entry.lastActivity)+tolerance < s.cooldown {
		s.mu.Unlock()
		return
	}
	delete(s.entries, key)
	task := entry.task
	fn := s.onTrigger
	s.mu.Unlock()

	if fn != nil {
		fn(key, task)
	}
}
