package workstream

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

type blockingExecutor struct {
	started chan struct{}
	active  atomic.Int32
	maxSeen atomic.Int32
}

func (e *blockingExecutor) ExecuteSubagent(ctx context.Context, item dto.SubagentDispatchItem) (string, error) {
	cur := e.active.Add(1)
	for {
		prev := e.maxSeen.Load()
		if cur <= prev || e.maxSeen.CompareAndSwap(prev, cur) {
			break
		}
	}
	e.started <- struct{}{}
	<-ctx.Done()
	e.active.Add(-1)
	return "", ctx.Err()
}

type memLedger struct {
	mu     sync.Mutex
	states map[string]dto.AsyncState
}

func (l *memLedger) Register(_ string, id, _ string, _ context.CancelFunc) (string, error) {
	return "bs-" + id, nil
}
func (l *memLedger) Note(string, string) {}
func (l *memLedger) Complete(handle string, state dto.AsyncState) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.states == nil {
		l.states = map[string]dto.AsyncState{}
	}
	l.states[handle] = state
}

func TestDispatcherBatchCancelAndConcurrency(t *testing.T) {
	exec := &blockingExecutor{started: make(chan struct{}, 4)}
	ledger := &memLedger{}
	d := NewDispatcher(exec, ledger)

	receipt, err := d.Dispatch(context.Background(), dto.SubagentDispatchRequest{
		ParentSessionID: "sess-1",
		MaxConcurrency:  2,
		Items: []dto.SubagentDispatchItem{
			{ID: "w1", Profile: "backend-coding", Goal: "g1"},
			{ID: "w2", Profile: "backend-coding", Goal: "g2"},
			{ID: "w3", Profile: "backend-coding", Goal: "g3"},
		},
	})
	if err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}
	if len(receipt.Entries) != 3 || receipt.BatchID == "" {
		t.Fatalf("unexpected receipt: %+v", receipt)
	}
	if got := d.InFlightCount("sess-1"); got != 3 {
		t.Fatalf("InFlightCount = %d, want 3", got)
	}
	for i := 0; i < 2; i++ {
		select {
		case <-exec.started:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for batch items to start")
		}
	}
	time.Sleep(40 * time.Millisecond)
	if got := exec.maxSeen.Load(); got > 2 {
		t.Fatalf("MaxConcurrency=2 violated: max=%d", got)
	}

	if err := d.CancelBatch(context.Background(), receipt.BatchID); err != nil {
		t.Fatalf("CancelBatch failed: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if d.InFlightCount("sess-1") == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("in-flight count did not drain to 0 after CancelBatch: got %d", d.InFlightCount("sess-1"))
}
