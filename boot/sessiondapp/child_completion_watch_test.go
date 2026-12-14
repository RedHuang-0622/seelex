package sessiondapp

import (
	"context"
	"sync"
	"testing"
	"time"
)

type fakeChildWatchRuntime struct {
	mu         sync.Mutex
	reconciles int
	signals    int
	active     bool
	activity   chan struct{}
}

func newFakeChildWatchRuntime(active bool) *fakeChildWatchRuntime {
	return &fakeChildWatchRuntime{active: active, activity: make(chan struct{}, 1)}
}

func (f *fakeChildWatchRuntime) ReconcileChildSessions(context.Context) error {
	f.mu.Lock()
	f.reconciles++
	f.mu.Unlock()
	return nil
}

func (f *fakeChildWatchRuntime) ChildSessionActivityEvents() <-chan struct{} {
	return f.activity
}

func (f *fakeChildWatchRuntime) ChildSessionsActive() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active
}

func (f *fakeChildWatchRuntime) SignalAsyncRunEvents() {
	f.mu.Lock()
	f.signals++
	f.mu.Unlock()
}

func (f *fakeChildWatchRuntime) setActive(active bool) {
	f.mu.Lock()
	f.active = active
	f.mu.Unlock()
}

func (f *fakeChildWatchRuntime) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reconciles, f.signals
}

func TestChildCompletionWatchPollsWhileActiveAndStopsWhenIdle(t *testing.T) {
	runtime := newFakeChildWatchRuntime(true)
	stop := startChildCompletionWatch(context.Background(), runtime, "sess-parent", 10*time.Millisecond, nil)
	defer stop()

	deadline := time.Now().Add(time.Second)
	for {
		reconciles, signals := runtime.counts()
		if reconciles >= 3 && signals >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("活跃下级期间观察者没有持续对账并触发回填信号：reconciles=%d signals=%d", reconciles, signals)
		}
		time.Sleep(5 * time.Millisecond)
	}

	runtime.setActive(false)
	time.Sleep(40 * time.Millisecond)
	beforeReconciles, _ := runtime.counts()
	time.Sleep(60 * time.Millisecond)
	if afterReconciles, _ := runtime.counts(); afterReconciles > beforeReconciles+1 {
		t.Fatalf("下级全部终态后仍在对账：before=%d after=%d", beforeReconciles, afterReconciles)
	}

	// 下一次派发/追问的活动信号必须立刻唤醒一次对账。
	runtime.setActive(true)
	select {
	case runtime.activity <- struct{}{}:
	default:
	}
	deadline = time.Now().Add(time.Second)
	for {
		if reconciles, _ := runtime.counts(); reconciles > beforeReconciles+1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("活动信号没有唤醒观察者对账")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
