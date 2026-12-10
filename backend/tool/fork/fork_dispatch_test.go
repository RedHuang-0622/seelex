package fork

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

type fakeDispatchPort struct {
	mu          sync.Mutex
	lastReq     dto.SubagentDispatchRequest
	cancelledID string
}

func (f *fakeDispatchPort) Dispatch(_ context.Context, req dto.SubagentDispatchRequest) (dto.SubagentDispatchReceipt, error) {
	f.mu.Lock()
	f.lastReq = req
	f.mu.Unlock()
	entries := make([]dto.SubagentDispatchEntry, 0, len(req.Items))
	for _, it := range req.Items {
		entries = append(entries, dto.SubagentDispatchEntry{
			ID:     it.ID,
			Handle: "bs-" + it.ID,
			Status: dto.AsyncStateRunning.String(),
		})
	}
	return dto.SubagentDispatchReceipt{BatchID: "batch-1", Entries: entries}, nil
}

func (f *fakeDispatchPort) CancelBatch(_ context.Context, batchID string) error {
	f.mu.Lock()
	f.cancelledID = batchID
	f.mu.Unlock()
	return nil
}

func TestWorktreeRejectedWhenDisabled(t *testing.T) {
	tool := NewTool(Deps{
		CurrentSubagentPolicy:    func(context.Context) dto.SubagentPolicy { return dto.SubagentPolicy{} },
		SubagentTreeRegisterFork: func(string, string, []SubagentSpec) {},
		SubagentWorktreeEnabled:  false,
	})
	args := `{"subagents":[{"id":"s1","goal":"x","worktree":true}]}`
	if _, err := tool.Handle(context.Background(), args); !errors.Is(err, ErrWorktreeNotPermitted) {
		t.Fatalf("expected ErrWorktreeNotPermitted when setting disabled, got %v", err)
	}
}

func TestWorktreeForwardedWhenEnabled(t *testing.T) {
	port := &fakeDispatchPort{}
	tool := NewTool(Deps{
		CurrentSubagentPolicy:    func(context.Context) dto.SubagentPolicy { return dto.SubagentPolicy{} },
		SubagentTreeRegisterFork: func(string, string, []SubagentSpec) {},
		DispatchPort:             port,
		SubagentWorktreeEnabled:  true,
	})
	args := `{"subagents":[{"id":"s1","goal":"x","worktree":true}]}`
	if _, err := tool.Handle(context.Background(), args); err != nil {
		t.Fatalf("Handle failed: %v", err)
	}
	if len(port.lastReq.Items) != 1 || !port.lastReq.Items[0].Worktree {
		t.Fatalf("expected Worktree=true forwarded to DispatchPort, got %+v", port.lastReq.Items)
	}
}

func TestSubagentSpecCarriesProfile(t *testing.T) {
	port := &fakeDispatchPort{}
	tool := NewTool(Deps{
		CurrentSubagentPolicy:    func(context.Context) dto.SubagentPolicy { return dto.SubagentPolicy{} },
		SubagentTreeRegisterFork: func(string, string, []SubagentSpec) {},
		DispatchPort:             port,
	})
	args := `{"subagents":[{"id":"s1","profile":"backend-coding","goal":"check API"}],"max_concurrency":2}`
	if _, err := tool.Handle(context.Background(), args); err != nil {
		t.Fatalf("Handle failed: %v", err)
	}
	if len(port.lastReq.Items) != 1 || port.lastReq.Items[0].Profile != "backend-coding" {
		t.Fatalf("expected Profile=backend-coding forwarded to DispatchPort, got %+v", port.lastReq.Items)
	}
	if port.lastReq.MaxConcurrency != 2 {
		t.Fatalf("expected MaxConcurrency=2, got %d", port.lastReq.MaxConcurrency)
	}
}

type fakeJobs struct {
	mu        sync.Mutex
	cancels   map[string]context.CancelFunc
	completed map[string]dto.AsyncState
	seq       int
}

func (f *fakeJobs) Add(spec SubagentJobSpec, cancel context.CancelFunc) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cancels == nil {
		f.cancels = map[string]context.CancelFunc{}
		f.completed = map[string]dto.AsyncState{}
	}
	f.seq++
	h := "bs-" + spec.ID
	f.cancels[h] = cancel
	return h, nil
}
func (f *fakeJobs) Note(string, string) {}
func (f *fakeJobs) Complete(handle string, state dto.AsyncState) {
	f.mu.Lock()
	f.completed[handle] = state
	f.mu.Unlock()
}

func TestBatchKillCancelsAllChildren(t *testing.T) {
	jobs := &fakeJobs{}
	var active atomic.Int32
	var maxSeen atomic.Int32
	started := make(chan struct{}, 4)

	tool := NewTool(Deps{
		CurrentSubagentPolicy:    func(context.Context) dto.SubagentPolicy { return dto.SubagentPolicy{} },
		SubagentTreeRegisterFork: func(string, string, []SubagentSpec) {},
		SubagentTreeSummaryFor:   func(string) string { return "" },
		Jobs:                     jobs,
		RunSubagent: func(ctx context.Context, id, goal, taskID string, maxLoops int, worktree bool) (string, error) {
			cur := active.Add(1)
			for {
				prev := maxSeen.Load()
				if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
					break
				}
			}
			started <- struct{}{}
			<-ctx.Done()
			active.Add(-1)
			return "", ctx.Err()
		},
	})

	args, _ := json.Marshal(Input{
		MaxConcurrency: 2,
		Subagents: []SubagentSpec{
			{ID: "a", Goal: "g1"},
			{ID: "b", Goal: "g2"},
			{ID: "c", Goal: "g3"},
		},
	})
	if _, err := tool.Handle(context.Background(), string(args)); err != nil {
		t.Fatalf("Handle failed: %v", err)
	}
	// Wait for 2 concurrent children to start; 3rd must be held by MaxConcurrency=2.
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for subagents to start")
		}
	}
	time.Sleep(50 * time.Millisecond)
	if got := maxSeen.Load(); got > 2 {
		t.Fatalf("MaxConcurrency=2 violated: max concurrent = %d", got)
	}
	// Cancel via first handle cancels whole batch.
	jobs.mu.Lock()
	cancelA := jobs.cancels["bs-a"]
	jobs.mu.Unlock()
	cancelA()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		jobs.mu.Lock()
		doneCount := len(jobs.completed)
		jobs.mu.Unlock()
		if doneCount == 3 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected all 3 children to settle after batch kill")
}
