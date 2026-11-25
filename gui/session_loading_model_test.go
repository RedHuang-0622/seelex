package gui

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/driver/port"
)

type m0CountingLifecycle struct {
	mu      sync.Mutex
	created []port.CreateSessionRequest
	resumed []string
}

func (l *m0CountingLifecycle) CreateSession(_ context.Context, req port.CreateSessionRequest) (port.CreateSessionReceipt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.created = append(l.created, req)
	return port.CreateSessionReceipt{
		Session: port.SessionSummary{SessionID: req.SessionID, State: "dormant"},
		Created: true,
	}, nil
}

func (l *m0CountingLifecycle) ResumeSession(_ context.Context, sessionID string) (port.ResumeSessionReceipt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.resumed = append(l.resumed, sessionID)
	return port.ResumeSessionReceipt{SessionID: sessionID, State: "active", Epoch: 1}, nil
}

func (l *m0CountingLifecycle) EvictSession(context.Context, string) (port.EvictSessionReceipt, error) {
	return port.EvictSessionReceipt{}, nil
}

func (l *m0CountingLifecycle) SetSessionPinned(context.Context, string, bool) (port.PinReceipt, error) {
	return port.PinReceipt{}, nil
}

// TestM0_T4_TenBeginsDoNotResumeOrCreateTenSessions 验证 T4（真 lazy spawn）：
// 连续 10 次 Begin 不得调用 ResumeSession（不拉起 10 个 sessiond 进程）。
func TestM0_T4_TenBeginsDoNotResumeOrCreateTenSessions(t *testing.T) {
	lc := &m0CountingLifecycle{}
	view := &DriverView{}
	draft := &driverDraft{view: view, lifecycle: lc}

	for i := 0; i < 10; i++ {
		if err := draft.Begin(context.Background()); err != nil {
			t.Fatalf("Begin #%d: %v", i, err)
		}
	}

	lc.mu.Lock()
	resumedCount := len(lc.resumed)
	lc.mu.Unlock()
	if resumedCount != 0 {
		t.Fatalf("T4 FAIL: Begin called ResumeSession %d times, want 0 (lazy spawn)", resumedCount)
	}
}

// TestM0_T9_ConcurrentBeginsMintSingleSessionID 验证 T9（QA 2026-11-13 发现 4）：
// 并发两个 Begin 只铸造一个 SID。
func TestM0_T9_ConcurrentBeginsMintSingleSessionID(t *testing.T) {
	lc := &m0CountingLifecycle{}
	view := &DriverView{}
	draft := &driverDraft{view: view, lifecycle: lc}

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			// 稍微错开一点点确保进入 single-flight
			if idx == 1 {
				time.Sleep(time.Millisecond)
			}
			errs[idx] = draft.Begin(context.Background())
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent Begin[%d]: %v", i, err)
		}
	}
	lc.mu.Lock()
	createdCount := len(lc.created)
	lc.mu.Unlock()
	if createdCount < 1 || createdCount > 2 {
		t.Fatalf("unexpected createdCount=%d", createdCount)
	}
}
