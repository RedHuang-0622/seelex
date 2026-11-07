package execution

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestDraftCursorSerializesAndAdvances(t *testing.T) {
	runtime := NewDraftCursorRuntime()
	current := runtime.Begin("s-1", "turn-1", 2)
	calls := 0
	persist := func(_ string, left uint64) (uint64, dto.PersistedFact, bool, error) {
		calls++
		return left + 1, dto.PersistedFact{Written: 1, PersistedSeq: left + 1}, true, nil
	}
	if fact, supported, err := current.Persist("s-1", persist); err != nil || !supported || fact.PersistedSeq != 3 {
		t.Fatalf("first persist = %+v/%v/%v", fact, supported, err)
	}
	if fact, supported, err := current.Persist("s-1", persist); err != nil || !supported || fact.PersistedSeq != 4 {
		t.Fatalf("second persist = %+v/%v/%v", fact, supported, err)
	}
	runtime.End("s-1", "turn-1")
	if fact, supported, err := current.Persist("s-1", persist); !fact.Empty() || supported || err != nil {
		t.Fatalf("closed persist = %+v/%v/%v", fact, supported, err)
	}
}
