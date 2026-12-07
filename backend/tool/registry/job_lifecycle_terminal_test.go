package registry

import (
	"sync"
	"testing"
	"time"
)

func TestJobObserverReceivesTerminalStateExitCodeAndSummary(t *testing.T) {
	router := asyncTestRouter(t, true)
	ctx := asyncTestCtx(t.TempDir(), "sess-term-event")

	var mu sync.Mutex
	var finished JobEvent
	doneCh := make(chan struct{}, 1)
	router.SetJobObserver(func(ev JobEvent) {
		if !ev.Running {
			mu.Lock()
			finished = ev
			mu.Unlock()
			select {
			case doneCh <- struct{}{}:
			default:
			}
		}
	})

	ack := dispatchForTest(t, router, ctx, "echo terminal-summary-ok")
	select {
	case <-doneCh:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for job finished observer event")
	}

	mu.Lock()
	got := finished
	mu.Unlock()
	if got.Handle != ack.Handle {
		t.Fatalf("finished.Handle = %q, want %q", got.Handle, ack.Handle)
	}
	if got.State != asyncStateDone.String() {
		t.Fatalf("finished.State = %q, want %q", got.State, asyncStateDone.String())
	}
	if got.ExitCode != 0 {
		t.Fatalf("finished.ExitCode = %d, want 0", got.ExitCode)
	}
	if got.Summary == "" {
		t.Fatal("finished.Summary must be populated on terminal job event")
	}
}
