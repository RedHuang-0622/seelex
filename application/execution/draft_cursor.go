package execution

import (
	"sync"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

type draftCursorTurn struct {
	mu      sync.Mutex
	batchID string
	left    uint64
	closed  bool
}

// DraftCursorRuntime owns per-session draft snapshot cursors.
type DraftCursorRuntime struct {
	mu    sync.Mutex
	turns map[string]*draftCursorTurn
}

// NewDraftCursorRuntime constructs the cursor registry.
func NewDraftCursorRuntime() *DraftCursorRuntime {
	return &DraftCursorRuntime{turns: make(map[string]*draftCursorTurn)}
}

// Begin starts or replaces one session's cursor.
func (runtime *DraftCursorRuntime) Begin(sessionID, batchID string, left uint64) *draftCursorTurn {
	if runtime == nil || sessionID == "" || batchID == "" {
		return nil
	}
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	if runtime.turns == nil {
		runtime.turns = make(map[string]*draftCursorTurn)
	}
	current := &draftCursorTurn{batchID: batchID, left: left}
	runtime.turns[sessionID] = current
	return current
}

// Current returns the active cursor.
func (runtime *DraftCursorRuntime) Current(sessionID string) *draftCursorTurn {
	if runtime == nil || sessionID == "" {
		return nil
	}
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	return runtime.turns[sessionID]
}

// End closes the matching cursor.
func (runtime *DraftCursorRuntime) End(sessionID, batchID string) {
	if runtime == nil || sessionID == "" {
		return
	}
	runtime.mu.Lock()
	current := runtime.turns[sessionID]
	if current != nil && (batchID == "" || current.batchID == batchID) {
		current.closed = true
		delete(runtime.turns, sessionID)
	}
	runtime.mu.Unlock()
}

// Persist serializes one write and advances only on success.
func (current *draftCursorTurn) Persist(
	sessionID string,
	persist func(string, uint64) (uint64, dto.PersistedFact, bool, error),
) (dto.PersistedFact, bool, error) {
	if current == nil || persist == nil {
		return dto.PersistedFact{}, false, nil
	}
	current.mu.Lock()
	defer current.mu.Unlock()
	if current.closed {
		return dto.PersistedFact{}, false, nil
	}
	right, fact, supported, err := persist(sessionID, current.left)
	if err == nil && supported {
		current.left = right
	}
	return fact, supported, err
}
