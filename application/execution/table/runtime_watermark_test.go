package table

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestRuntimePersistedFactIsMonotonicPerSession(t *testing.T) {
	runtime := NewRuntime(RuntimeDeps{})
	defer runtime.Close()

	runtime.NotePersistedFact("session-a", dto.PersistedFact{Written: 2, PersistedSeq: 7})
	runtime.NotePersistedFact("session-a", dto.PersistedFact{Written: 1, PersistedSeq: 5})
	if got := runtime.persistedSeq("session-a"); got != 7 {
		t.Fatalf("older durable fact moved watermark backwards: %d", got)
	}
	runtime.NotePersistedFact("session-a", dto.PersistedFact{PersistedSeq: 9})
	if got := runtime.persistedSeq("session-a"); got != 9 {
		t.Fatalf("new durable fact did not advance watermark: %d", got)
	}
	if got := runtime.persistedSeq("session-b"); got != 0 {
		t.Fatalf("unrelated session inherited watermark: %d", got)
	}
}
