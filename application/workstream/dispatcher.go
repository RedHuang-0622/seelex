package workstream

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// Executor runs a single subagent dispatch unit (typically via cross-process
// SubsessionSpawner in the backend adapter).
type Executor interface {
	ExecuteSubagent(ctx context.Context, item dto.SubagentDispatchItem) (string, error)
}

// JobLedger records asynchronous subagent handles and their terminal states.
type JobLedger interface {
	Register(sessionID, id, goal string, cancel context.CancelFunc) (string, error)
	Note(handle, text string)
	Complete(handle string, state dto.AsyncState)
}

// Dispatcher implements contract.DispatchPort with per-batch cancel groups,
// concurrency limiting, and per-session in-flight tracking.
type Dispatcher struct {
	executor Executor
	ledger   JobLedger
	seq      atomic.Uint64

	mu       sync.Mutex
	batches  map[string]context.CancelFunc
	inFlight map[string]int
}

var _ contract.DispatchPort = (*Dispatcher)(nil)

// NewDispatcher constructs a workstream Dispatcher.
func NewDispatcher(executor Executor, ledger JobLedger) *Dispatcher {
	return &Dispatcher{
		executor: executor,
		ledger:   ledger,
		batches:  make(map[string]context.CancelFunc),
		inFlight: make(map[string]int),
	}
}

// InFlightCount returns the number of currently running subagent units for a
// parent session (used by M3 goal_done in-flight gate).
func (d *Dispatcher) InFlightCount(sessionID string) int {
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.inFlight[strings.TrimSpace(sessionID)]
}

// Dispatch launches one or more subagent units as a single cancellable batch.
func (d *Dispatcher) Dispatch(ctx context.Context, req dto.SubagentDispatchRequest) (dto.SubagentDispatchReceipt, error) {
	if d == nil || d.executor == nil {
		return dto.SubagentDispatchReceipt{}, errors.New("workstream: subagent executor is not configured")
	}
	if len(req.Items) == 0 {
		return dto.SubagentDispatchReceipt{}, errors.New("workstream: at least one dispatch item is required")
	}
	batchID := strings.TrimSpace(req.BatchID)
	if batchID == "" {
		batchID = fmt.Sprintf("batch-%d", d.seq.Add(1))
	}
	timeout := time.Duration(req.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 2 * time.Hour
	}
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)

	d.mu.Lock()
	d.batches[batchID] = cancel
	d.mu.Unlock()

	sessionID := strings.TrimSpace(req.ParentSessionID)
	entries := make([]dto.SubagentDispatchEntry, 0, len(req.Items))
	type launched struct {
		item   dto.SubagentDispatchItem
		handle string
	}
	queue := make([]launched, 0, len(req.Items))

	for _, item := range req.Items {
		handle := "bs-" + strings.TrimSpace(item.ID)
		if d.ledger != nil {
			var err error
			handle, err = d.ledger.Register(sessionID, item.ID, item.Goal, cancel)
			if err != nil {
				cancel()
				for _, prev := range queue {
					d.ledger.Complete(prev.handle, dto.AsyncStateFailed)
				}
				d.clearBatch(batchID)
				return dto.SubagentDispatchReceipt{}, err
			}
		}
		queue = append(queue, launched{item: item, handle: handle})
		entries = append(entries, dto.SubagentDispatchEntry{
			ID:           item.ID,
			Handle:       handle,
			SubSessionID: item.ID,
			ProfileID:    item.Profile,
			ProfileHash:  item.ProfileHash,
			Persistence:  item.Persistence,
			Status:       dto.AsyncStateRunning.String(),
		})
	}

	d.addInFlight(sessionID, len(queue))

	go func() {
		defer cancel()
		defer d.clearBatch(batchID)
		var sem chan struct{}
		if req.MaxConcurrency > 0 {
			sem = make(chan struct{}, req.MaxConcurrency)
		}
		var wg sync.WaitGroup
		for _, unit := range queue {
			wg.Add(1)
			go func(unit launched) {
				defer wg.Done()
				defer d.addInFlight(sessionID, -1)
				if sem != nil {
					select {
					case sem <- struct{}{}:
						defer func() { <-sem }()
					case <-runCtx.Done():
						if d.ledger != nil {
							d.ledger.Complete(unit.handle, dto.AsyncStateKilled)
						}
						return
					}
				}
				output, runErr := d.executor.ExecuteSubagent(runCtx, unit.item)
				state := dto.AsyncStateDone
				switch {
				case runErr != nil && runCtx.Err() != nil:
					state = dto.AsyncStateKilled
				case runErr != nil:
					state = dto.AsyncStateFailed
				}
				if d.ledger != nil {
					body := strings.TrimSpace(output)
					if runErr != nil {
						if body != "" {
							body += "\n"
						}
						body += runErr.Error()
					}
					if body != "" {
						d.ledger.Note(unit.handle, body+"\n")
					}
					d.ledger.Complete(unit.handle, state)
				}
			}(unit)
		}
		wg.Wait()
	}()

	return dto.SubagentDispatchReceipt{
		BatchID: batchID,
		Entries: entries,
	}, nil
}

// CancelBatch cancels every running child in the given batch.
func (d *Dispatcher) CancelBatch(_ context.Context, batchID string) error {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	cancel := d.batches[strings.TrimSpace(batchID)]
	d.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

func (d *Dispatcher) clearBatch(batchID string) {
	d.mu.Lock()
	delete(d.batches, batchID)
	d.mu.Unlock()
}

func (d *Dispatcher) addInFlight(sessionID string, delta int) {
	if sessionID == "" {
		return
	}
	d.mu.Lock()
	next := d.inFlight[sessionID] + delta
	if next <= 0 {
		delete(d.inFlight, sessionID)
	} else {
		d.inFlight[sessionID] = next
	}
	d.mu.Unlock()
}
