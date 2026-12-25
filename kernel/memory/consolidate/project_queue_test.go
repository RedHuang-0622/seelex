package consolidate

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store/memory"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// TestProjectQueueEDFPriorityAndAoICoalescing 验证 D9：
//  1. EDF×cμ 插队：快过期 60k 大上下文（剩 35s）优先于 5k 小上下文（剩 110s）出队；
//  2. AoI 同会话队内覆盖合并：保持原 LeftLine、取 RightLine=max、更新最新 ReplaySnapshot 与 ExpireAt；
//  3. TTL 超窗自动降级：排队后 now + Δ(L) > ExpireAt 时清空 ReplaySnapshot 降级增量摘要；
//  4. Little's Law 全局并发槽 C_max 严格限流 + 暂停/恢复 + Status 快照。
func TestProjectQueueEDFPriorityAndAoICoalescing(t *testing.T) {
	baseNow := time.Date(2026, 12, 25, 14, 0, 0, 0, time.UTC)

	// 1. 验证 EDF×cμ 最大堆排序与 AoI 同会话合并。
	q := NewEDFTaskQueue()
	coalesced, _ := q.Enqueue(ConsolidationTask{
		SessionID:      "sess-small",
		LeftLine:       1,
		RightLine:      10,
		TokenEstimate:  5000,
		ExpireAt:       baseNow.Add(110 * time.Second),
		ReplaySnapshot: []byte("small-v1"),
	}, baseNow)
	if coalesced {
		t.Fatal("first enqueue must not report coalesced")
	}

	q.Enqueue(ConsolidationTask{
		SessionID:      "sess-large-urgent",
		LeftLine:       1,
		RightLine:      50,
		TokenEstimate:  60000,
		ExpireAt:       baseNow.Add(35 * time.Second),
		ReplaySnapshot: []byte("large-v1"),
	}, baseNow)

	// 同会话二次入队触发 AoI 合并：保留 LeftLine=1，更新 RightLine=80 与最新快照。
	coalesced, depth := q.Enqueue(ConsolidationTask{
		SessionID:      "sess-large-urgent",
		LeftLine:       50,
		RightLine:      80,
		TokenEstimate:  65000,
		ExpireAt:       baseNow.Add(30 * time.Second),
		ReplaySnapshot: []byte("large-v2"),
		DeltaText:      "latest delta",
	}, baseNow)
	if !coalesced || depth != 2 || q.CoalescedCount() != 1 {
		t.Fatalf("expected AoI coalescing (coalesced=%v depth=%d count=%d)", coalesced, depth, q.CoalescedCount())
	}

	first, ok := q.Pop(baseNow)
	if !ok || first.SessionID != "sess-large-urgent" {
		t.Fatalf("expected urgent 65k task popped first by EDF×cμ, got %q", first.SessionID)
	}
	if first.LeftLine != 1 || first.RightLine != 80 || string(first.ReplaySnapshot) != "large-v2" {
		t.Fatalf("AoI coalesced fields wrong: left=%d right=%d snap=%q", first.LeftLine, first.RightLine, first.ReplaySnapshot)
	}

	second, ok := q.Pop(baseNow)
	if !ok || second.SessionID != "sess-small" {
		t.Fatalf("expected sess-small popped second, got %q", second.SessionID)
	}

	// 2. 验证 Little's Law 公式计算。
	if capVal := ComputeLittleConcurrencyCap(8, 0.2, 6.0); capVal != 2 {
		t.Fatalf("ComputeLittleConcurrencyCap = %d, want 2", capVal)
	}

	// 3. 验证 QueueManager：Little's Law 并发槽上限 C_max=2、Pause/Resume、TTL 超窗降级。
	clock := &fakeClock{now: baseNow}
	var (
		inFlight       atomic.Int32
		maxInFlight    atomic.Int32
		degradedSeen   atomic.Bool
		processedCount atomic.Int32
	)
	doneCh := make(chan struct{}, 8)

	mgr := NewQueueManager(2, func(_ context.Context, task ConsolidationTask) (dto.MemoryConsolidationReport, error) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		if task.SessionID == "sess-expired" && task.ReplaySnapshot == nil {
			degradedSeen.Store(true)
		}
		time.Sleep(25 * time.Millisecond)
		inFlight.Add(-1)
		processedCount.Add(1)
		doneCh <- struct{}{}
		return dto.MemoryConsolidationReport{
			ConsolidationID: "c-" + task.SessionID,
			Scope:           task.Scope,
			ProjectID:       task.ProjectID,
			SessionID:       task.SessionID,
		}, nil
	}, clock)
	defer func() { _ = mgr.Shutdown(context.Background()) }()

	// 先暂停 project:p-expired，入队一个已逼近过期的任务，验证暂停态与恢复后超窗降级。
	mgr.Pause("project:p-expired")
	if !mgr.IsPaused("project:p-expired") {
		t.Fatal("expected project:p-expired paused")
	}
	mgr.Enqueue(ConsolidationTask{
		Scope:          memory.ScopeProject,
		ProjectID:      "p-expired",
		SessionID:      "sess-expired",
		TokenEstimate:  60000, // Δ ≈ 7s
		ExpireAt:       baseNow.Add(3 * time.Second),
		ReplaySnapshot: []byte("will-expire"),
	})

	status := mgr.Status()
	if len(status.PausedScopes) != 1 || status.PausedScopes[0] != "project:p-expired" {
		t.Fatalf("unexpected paused scopes: %v", status.PausedScopes)
	}

	// 向 4 个不同项目并行投递任务，验证全局并发严格 <= 2。
	for i := 0; i < 4; i++ {
		mgr.Enqueue(ConsolidationTask{
			Scope:         memory.ScopeProject,
			ProjectID:     fmt.Sprintf("p-%d", i),
			SessionID:     fmt.Sprintf("s-%d", i),
			TokenEstimate: 10000,
			ExpireAt:      baseNow.Add(200 * time.Second),
		})
	}
	mgr.Resume("project:p-expired")

	for i := 0; i < 5; i++ {
		select {
		case <-doneCh:
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for task %d/5", i+1)
		}
	}

	if got := maxInFlight.Load(); got > 2 {
		t.Fatalf("Little's Law concurrency cap violated: maxInFlight=%d > 2", got)
	}
	if !degradedSeen.Load() {
		t.Fatal("expected TTL-overflow task to degrade ReplaySnapshot to nil")
	}
	if got := processedCount.Load(); got != 5 {
		t.Fatalf("expected 5 processed tasks, got %d", got)
	}
}

// BenchmarkProjectQueueEDFPop 验证 100 个排队任务时 EDF×cμ 最大堆出队延迟（目标 < 1 μs）。
func BenchmarkProjectQueueEDFPop(b *testing.B) {
	now := time.Date(2026, 12, 25, 14, 0, 0, 0, time.UTC)
	q := NewEDFTaskQueue()
	for i := 0; i < 100; i++ {
		q.Enqueue(ConsolidationTask{
			SessionID:     fmt.Sprintf("sess-%03d", i),
			TokenEstimate: 4000 + (i%10)*6000,
			ExpireAt:      now.Add(time.Duration(20+i*3) * time.Second),
		}, now)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		task, ok := q.Pop(now)
		if !ok {
			b.Fatal("empty queue")
		}
		q.Enqueue(task, now)
	}
}
