package consolidate

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store/memory"
)

type stubWarmReplayer struct {
	mu       sync.Mutex
	requests []WarmReplayRequest
	respFn   func(req WarmReplayRequest) (WarmReplayResponse, error)
}

func (s *stubWarmReplayer) Replay(_ context.Context, req WarmReplayRequest) (WarmReplayResponse, error) {
	s.mu.Lock()
	s.requests = append(s.requests, req)
	fn := s.respFn
	s.mu.Unlock()
	if fn != nil {
		return fn(req)
	}
	return WarmReplayResponse{Text: `{"l1_ops":[],"global_promotions":[]}`, WarmCacheHit: len(req.ReplaySnapshot) > 0}, nil
}

// TestIdleSchedulerTriggersWarmReplayWithinCacheTTL 验证 D1：
// 回合进入 idle 后在缓存 TTL 内触发无状态热缓存重放，透传只读 ReplaySnapshot，
// 命中热缓存且不修改主会话快照/prefix_key。
func TestIdleSchedulerTriggersWarmReplayWithinCacheTTL(t *testing.T) {
	baseDir := t.TempDir()
	prefixSnapshot := []byte(`{"prefix_key":"pk-session-001","messages":["user: init repo","assistant: done"]}`)
	snapshotBefore := string(prefixSnapshot)

	replayer := &stubWarmReplayer{
		respFn: func(req WarmReplayRequest) (WarmReplayResponse, error) {
			plan := ExtractionPlan{
				L1Ops: []CRUDOp{{
					Action:     OpAdd,
					ID:         "repo-go-version",
					Kind:       memory.KindFact,
					Confidence: memory.ConfidenceObserved,
					Salience:   0.9,
					Title:      "Go 1.24 toolchain required",
					Body:       "2026-12-25: Project requires Go 1.24 for build and test.",
					Tags:       []string{"go", "toolchain"},
					Evidence:   []memory.Evidence{{SessionID: "sess-d1", FromTurn: 1, ToTurn: 1, Quote: "go 1.24"}},
				}},
			}
			raw, _ := json.Marshal(plan)
			return WarmReplayResponse{
				Text:         string(raw),
				InputTokens:  12000,
				OutputTokens: 180,
				WarmCacheHit: len(req.ReplaySnapshot) > 0,
			}, nil
		},
	}

	cons := NewConsolidator(DefaultLedgerAdapter{}, replayer, dto.DefaultMemoryConsolidationConfig())

	triggered := make(chan ProjectTaskResult, 1)
	sched := NewIdleScheduler(35*time.Millisecond, RealClock{}, func(_ string, task ConsolidationTask) {
		res, err := cons.RunProjectTask(context.Background(), task)
		if err != nil {
			t.Errorf("RunProjectTask failed: %v", err)
			return
		}
		triggered <- res
	})
	defer sched.Stop()

	turnEnd := time.Now().UTC()
	next := sched.OnTurnIdle("sess-d1", ConsolidationTask{
		ProjectID:      "proj-1",
		BaseDir:        baseDir,
		Scope:          memory.ScopeProject,
		SessionID:      "sess-d1",
		RightLine:      12,
		TokenEstimate:  12000,
		ExpireAt:       turnEnd.Add(5 * time.Minute),
		DeltaText:      "Project requires Go 1.24",
		ReplaySnapshot: prefixSnapshot,
		SourceKind:     dto.MemorySourceSession,
	})
	if next.IsZero() {
		t.Fatal("expected non-zero NextConsolidationAt")
	}

	select {
	case res := <-triggered:
		if !res.Report.WarmCacheHit {
			t.Fatalf("expected WarmCacheHit=true, got false")
		}
		if res.Report.DegradedToDelta {
			t.Fatalf("expected DegradedToDelta=false within cache TTL")
		}
		if len(res.Report.Added) != 1 || res.Report.Added[0] != "repo-go-version" {
			t.Fatalf("unexpected Added: %v", res.Report.Added)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for idle scheduler trigger")
	}

	// 主会话快照内容零修改（prefix_key 零失效）。
	if string(prefixSnapshot) != snapshotBefore {
		t.Fatalf("replay snapshot was mutated")
	}
	replayer.mu.Lock()
	if len(replayer.requests) != 1 || string(replayer.requests[0].ReplaySnapshot) != snapshotBefore {
		t.Fatalf("expected exact ReplaySnapshot forwarded to WarmReplayPort")
	}
	replayer.mu.Unlock()
}

// TestIdleSchedulerResetsTimerOnComposerActivity 验证 D2：
// 冷却期内收到输入框心跳 OnComposerActivity 时取消原倒计时并顺延，期间 0 触发；
// 停止输入后等待完整冷却期才触发一次；新回合 Cancel 可彻底取消。
func TestIdleSchedulerResetsTimerOnComposerActivity(t *testing.T) {
	var fireCount atomic.Int32
	firedAt := make(chan time.Time, 2)

	cooldown := 80 * time.Millisecond
	sched := NewIdleScheduler(cooldown, RealClock{}, func(_ string, _ ConsolidationTask) {
		fireCount.Add(1)
		firedAt <- time.Now()
	})
	defer sched.Stop()

	start := time.Now()
	sched.OnTurnIdle("sess-d2", ConsolidationTask{SessionID: "sess-d2"})

	// 模拟在冷却期结束前连续 3 次收到输入框心跳（每次间隔 40ms < 80ms）。
	for i := 0; i < 3; i++ {
		time.Sleep(40 * time.Millisecond)
		next, ok := sched.OnComposerActivity("sess-d2")
		if !ok || next.IsZero() {
			t.Fatalf("expected OnComposerActivity to reset active timer on beat %d", i)
		}
		if got := fireCount.Load(); got != 0 {
			t.Fatalf("expected 0 triggers during active typing (beat %d), got %d", i, got)
		}
	}

	// 停止输入后应完整等待 cooldown 才触发。
	select {
	case ts := <-firedAt:
		elapsed := ts.Sub(start)
		if elapsed < 180*time.Millisecond {
			t.Fatalf("fired too early (%v); timer was not reset by composer activity", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for delayed idle trigger")
	}

	if got := fireCount.Load(); got != 1 {
		t.Fatalf("expected exactly 1 trigger, got %d", got)
	}

	// 验证新回合开始调用 Cancel 彻底取消定时器。
	sched.OnTurnIdle("sess-cancel", ConsolidationTask{SessionID: "sess-cancel"})
	if !sched.Cancel("sess-cancel") {
		t.Fatal("expected Cancel to return true for active entry")
	}
	time.Sleep(120 * time.Millisecond)
	if got := fireCount.Load(); got != 1 {
		t.Fatalf("cancelled timer must not fire, got fireCount=%d", got)
	}
}

// BenchmarkOnComposerActivity 验证输入框心跳重置定时器的纯内存延迟（目标 < 500ns）。
func BenchmarkOnComposerActivity(b *testing.B) {
	sched := NewIdleScheduler(3*time.Minute, RealClock{}, func(string, ConsolidationTask) {})
	defer sched.Stop()
	sched.OnTurnIdle("sess-bench", ConsolidationTask{SessionID: "sess-bench"})

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, ok := sched.OnComposerActivity("sess-bench")
		if !ok {
			b.Fatal("expected active session")
		}
	}
}
