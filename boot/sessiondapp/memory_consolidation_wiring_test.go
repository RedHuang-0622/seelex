package sessiondapp

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	storememory "github.com/RedHuang-0622/seelex/store/memory"
)

type stubHubMemoryEnqueuer struct {
	mu       sync.Mutex
	requests []contracthub.MemoryEnqueueRequest
	ch       chan contracthub.MemoryEnqueueRequest
	hook     func(ctx context.Context, req contracthub.MemoryEnqueueRequest) (contracthub.MemoryEnqueueResponse, error)
}

func newStubHubMemoryEnqueuer() *stubHubMemoryEnqueuer {
	return &stubHubMemoryEnqueuer{
		ch: make(chan contracthub.MemoryEnqueueRequest, 16),
	}
}

func (s *stubHubMemoryEnqueuer) Enqueue(ctx context.Context, req contracthub.MemoryEnqueueRequest) (contracthub.MemoryEnqueueResponse, error) {
	s.mu.Lock()
	s.requests = append(s.requests, req)
	hook := s.hook
	s.mu.Unlock()

	select {
	case s.ch <- req:
	default:
	}
	if hook != nil {
		return hook(ctx, req)
	}
	return contracthub.MemoryEnqueueResponse{
		Accepted: true,
		QueueKey: "project:" + req.ProjectID,
	}, nil
}

func (s *stubHubMemoryEnqueuer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

type activeSessionState struct {
	mu             sync.RWMutex
	prefixKey      string
	workingHistory []string
	replayBuf      []byte
	tokenEstimate  int
	mutations      atomic.Int32
}

func (a *activeSessionState) SnapshotReplayHistory(_ context.Context, _ string) (ReplaySnapshot, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return ReplaySnapshot{
		Data:          a.replayBuf,
		TokenEstimate: a.tokenEstimate,
	}, nil
}

type fixedTestClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fixedTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func TestMemoryConsolidationBridgeWarmReplayEnqueueAndZeroPrefixKeyMutation(t *testing.T) {
	enqueuer := newStubHubMemoryEnqueuer()
	// 模拟下游尝试就地篡改收到的数据，验证桥接器已做只读防御拷贝，主会话缓冲与 prefix_key 零变化。
	enqueuer.hook = func(_ context.Context, req contracthub.MemoryEnqueueRequest) (contracthub.MemoryEnqueueResponse, error) {
		if len(req.ReplaySnapshot) > 0 {
			req.ReplaySnapshot[0] = 'X'
		}
		return contracthub.MemoryEnqueueResponse{Accepted: true}, nil
	}

	rawReplay := []byte(`{"prefix_key":"pk-stable-001","messages":[{"role":"user","text":"use timestamp"}]}`)
	beforeReplay := string(rawReplay)
	sessionState := &activeSessionState{
		prefixKey:      "pk-stable-001",
		workingHistory: []string{"user: use timestamp", "assistant: updated schema"},
		replayBuf:      rawReplay,
		tokenEstimate:  18400,
	}

	turnTime := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	clock := &fixedTestClock{now: turnTime}

	cfg := dto.DefaultMemoryConsolidationConfig()
	cfg.IdleCooldown = 35 * time.Millisecond
	cfg.CacheTTL = 5 * time.Minute

	bridge := NewMemoryConsolidationBridge(enqueuer, sessionState, MemoryConsolidationBridgeConfig{
		Config: cfg,
		Clock:  clock,
	})
	defer bridge.Stop()

	next := bridge.OnTurnCompleted("sess-001", "proj-ecom", "/repo/.seelex", 42, "delta: switch to timestamp")
	if next.IsZero() {
		t.Fatal("expected non-zero NextConsolidationAt")
	}

	select {
	case req := <-enqueuer.ch:
		if req.Scope != storememory.ScopeProject {
			t.Fatalf("expected scope=%q, got %q", storememory.ScopeProject, req.Scope)
		}
		if req.ProjectID != "proj-ecom" || req.SessionID != "sess-001" || req.BaseDir != "/repo/.seelex" {
			t.Fatalf("unexpected identity fields: %+v", req)
		}
		if req.RightLine != 42 || req.TokenEstimate != 18400 {
			t.Fatalf("unexpected right_line=%d token_estimate=%d", req.RightLine, req.TokenEstimate)
		}
		if req.SourceKind != dto.MemorySourceSession {
			t.Fatalf("expected source_kind=%q, got %q", dto.MemorySourceSession, req.SourceKind)
		}
		wantExpire := turnTime.Add(5 * time.Minute)
		if !req.ExpireAt.Equal(wantExpire) {
			t.Fatalf("expected ExpireAt=%v (turnEnd + CacheTTL), got %v", wantExpire, req.ExpireAt)
		}
		if req.DeltaText != "delta: switch to timestamp" {
			t.Fatalf("unexpected DeltaText: %q", req.DeltaText)
		}
		if len(req.ReplaySnapshot) != len(beforeReplay) {
			t.Fatalf("expected replay snapshot length %d, got %d", len(beforeReplay), len(req.ReplaySnapshot))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for warm-replay enqueue")
	}

	// 验证主会话 WorkingHistory 与 prefix_key 零改动，原始 replayBuf 未被污染。
	if sessionState.prefixKey != "pk-stable-001" {
		t.Fatalf("prefix_key mutated: %q", sessionState.prefixKey)
	}
	if len(sessionState.workingHistory) != 2 || sessionState.workingHistory[0] != "user: use timestamp" {
		t.Fatalf("WorkingHistory mutated: %+v", sessionState.workingHistory)
	}
	if string(sessionState.replayBuf) != beforeReplay {
		t.Fatalf("session replay buffer mutated: got %q, want %q", string(sessionState.replayBuf), beforeReplay)
	}
	if sessionState.mutations.Load() != 0 {
		t.Fatalf("expected zero mutations on active session")
	}
}

func TestMemoryConsolidationBridgeComposerActivityResetsTimer(t *testing.T) {
	enqueuer := newStubHubMemoryEnqueuer()
	cfg := dto.DefaultMemoryConsolidationConfig()
	cfg.IdleCooldown = 90 * time.Millisecond

	bridge := NewMemoryConsolidationBridge(enqueuer, nil, MemoryConsolidationBridgeConfig{
		Config: cfg,
	})
	defer bridge.Stop()

	bridge.OnTurnCompleted("sess-typing", "proj-1", "/repo/.seelex", 10, "delta")

	// 在冷却期内连续发送输入框心跳，持续重置倒计时，期间必须 0 触发。
	for i := 0; i < 4; i++ {
		time.Sleep(45 * time.Millisecond)
		if next, ok := bridge.OnComposerActivity("sess-typing"); !ok || next.IsZero() {
			t.Fatalf("iteration %d: expected OnComposerActivity to reset pending timer", i)
		}
	}
	if got := enqueuer.count(); got != 0 {
		t.Fatalf("expected 0 enqueues while composer is active, got %d", got)
	}

	// 停止输入后等待超过冷却期，应触发 1 次。
	select {
	case req := <-enqueuer.ch:
		if req.SessionID != "sess-typing" {
			t.Fatalf("unexpected session_id: %q", req.SessionID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for post-activity enqueue")
	}
}

func TestMemoryConsolidationBridgeTurnStartedCancelsPendingTimer(t *testing.T) {
	enqueuer := newStubHubMemoryEnqueuer()
	cfg := dto.DefaultMemoryConsolidationConfig()
	cfg.IdleCooldown = 60 * time.Millisecond

	bridge := NewMemoryConsolidationBridge(enqueuer, nil, MemoryConsolidationBridgeConfig{
		Config: cfg,
	})
	defer bridge.Stop()

	bridge.OnTurnCompleted("sess-cancel", "proj-1", "/repo/.seelex", 20, "delta")
	if bridge.PendingCount() != 1 {
		t.Fatalf("expected PendingCount=1, got %d", bridge.PendingCount())
	}

	time.Sleep(20 * time.Millisecond)
	if !bridge.OnTurnStarted("sess-cancel") {
		t.Fatal("expected OnTurnStarted to cancel pending timer")
	}
	if bridge.PendingCount() != 0 {
		t.Fatalf("expected PendingCount=0 after cancel, got %d", bridge.PendingCount())
	}

	time.Sleep(100 * time.Millisecond)
	if got := enqueuer.count(); got != 0 {
		t.Fatalf("expected 0 enqueues after OnTurnStarted cancel, got %d", got)
	}
}

func TestMemoryConsolidationBridgeCleanStopWaitsForInFlightEnqueue(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var completed atomic.Bool

	enqueuer := newStubHubMemoryEnqueuer()
	enqueuer.hook = func(ctx context.Context, _ contracthub.MemoryEnqueueRequest) (contracthub.MemoryEnqueueResponse, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-ctx.Done():
		case <-release:
		}
		completed.Store(true)
		return contracthub.MemoryEnqueueResponse{Accepted: true}, ctx.Err()
	}

	cfg := dto.DefaultMemoryConsolidationConfig()
	cfg.IdleCooldown = 25 * time.Millisecond

	bridge := NewMemoryConsolidationBridge(enqueuer, nil, MemoryConsolidationBridgeConfig{
		Config: cfg,
	})
	bridge.OnTurnCompleted("sess-stop-1", "proj-1", "/repo/.seelex", 5, "delta-1")
	bridge.OnTurnCompleted("sess-stop-2", "proj-1", "/repo/.seelex", 6, "delta-2")

	// 等第一个任务进入在途 Enqueue，随即调用 Stop() 验证优雅退出与幂等性。
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for in-flight enqueue to start")
	}

	bridge.Stop()
	bridge.Stop() // 幂等调用不 panic

	if !completed.Load() {
		t.Fatal("expected Stop() to wait for in-flight enqueue cancellation/completion")
	}
	if bridge.PendingCount() != 0 {
		t.Fatalf("expected PendingCount=0 after Stop, got %d", bridge.PendingCount())
	}

	// Stop 后新增回合不再调度。
	if next := bridge.OnTurnCompleted("sess-after-stop", "proj-1", "/repo/.seelex", 7, "delta-3"); !next.IsZero() {
		t.Fatalf("expected zero NextConsolidationAt after Stop, got %v", next)
	}
	close(release)
}
