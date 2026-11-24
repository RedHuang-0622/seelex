package assemble

import (
	"context"
	"testing"

	taskcontext "github.com/RedHuang-0622/seelex/kernel/task"
	storecontext "github.com/RedHuang-0622/seelex/store/context"
)

func TestMemoryEpochKeepsBytesIndependentOfQuery(t *testing.T) {
	runtime := &Runtime{}
	runtime.SetMemoryEpoch("session-a", "frozen-memory")
	ctx := taskcontext.WithSessionID(context.Background(), "session-a")

	first := runtime.relatedMemoryBlocksForContext(ctx, "query one")
	second := runtime.relatedMemoryBlocksForContext(ctx, "query two")
	if len(first) != 1 || len(second) != 1 || len(first[0].Messages) != 1 || len(second[0].Messages) != 1 {
		t.Fatalf("frozen memory block shape changed: first=%+v second=%+v", first, second)
	}
	if first[0].Messages[0].Content == nil || second[0].Messages[0].Content == nil ||
		*first[0].Messages[0].Content != "frozen-memory" || *second[0].Messages[0].Content != "frozen-memory" {
		t.Fatalf("memory selection reran within one epoch: first=%+v second=%+v", first, second)
	}
	runtime.SetMemoryEpoch("session-a", "next-epoch")
	next := runtime.relatedMemoryBlocksForContext(ctx, "query three")
	if got := *next[0].Messages[0].Content; got != "next-epoch" {
		t.Fatalf("epoch roll did not replace frozen bytes: %q", got)
	}
}

func TestFrozenToolCatalogIsReadBySessionContext(t *testing.T) {
	runtime := &Runtime{}
	runtime.SetToolCatalogForSession("subagent-1", 1, []Tool{
		{Name: "read", Description: "read files"},
		{Name: "bash", Description: "shell"},
	})
	ctx := taskcontext.WithSessionID(context.Background(), "subagent-1")
	got := runtime.VisibleTools(ctx)
	if len(got) != 2 || got[0].Name != "read" || got[1].Name != "bash" {
		t.Fatalf("frozen tool catalog not returned: %+v", got)
	}
}

type stubMemoryEpochContextStore struct {
	frames []storecontext.CompactFrame
}

func (s stubMemoryEpochContextStore) Load(context.Context) error { return nil }
func (s stubMemoryEpochContextStore) PromptStackSnapshot() storecontext.PromptStackSnapshot {
	return storecontext.PromptStackSnapshot{CompactStack: s.frames}
}
func (s stubMemoryEpochContextStore) CompactStackSnapshot() []storecontext.CompactFrame {
	return s.frames
}
func (s stubMemoryEpochContextStore) PushCompact(storecontext.CompactFrame) error { return nil }
func (s stubMemoryEpochContextStore) SystemPrompt() string                        { return "" }
func (s stubMemoryEpochContextStore) GoalStackSnapshot() []storecontext.GoalFrame { return nil }
func (s stubMemoryEpochContextStore) ReplaceGoalStack([]storecontext.GoalFrame) error {
	return nil
}
func (s stubMemoryEpochContextStore) AppendGoalAudit(storecontext.GoalAuditEntry) error {
	return nil
}
func (s stubMemoryEpochContextStore) GoalAuditSnapshot() []storecontext.GoalAuditEntry { return nil }

func TestEmptyFrozenMemoryEpochNeverFallsBackToLiveQuery(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()

	sessionID := runtime.MainSessionID()
	if sessionID == "" {
		sessionID = "session-empty-freeze"
		if _, err := runtime.NewMainSessionWithID(sessionID, nil); err != nil {
			t.Fatal(err)
		}
	}
	runtime.AttachSessionContextStoreFor(sessionID, stubMemoryEpochContextStore{
		frames: []storecontext.CompactFrame{{
			SegmentID: "seg-1",
			From:      1,
			To:        4,
			Summary:   "billing invoice reconciliation bug fix",
		}},
	})
	if runtime.sessionContextStore() == nil {
		t.Fatal("precondition failed: sessionContextStore is nil")
	}
	// Freeze memory epoch as empty (e.g. turn 1 had no match).
	runtime.SetMemoryEpoch(sessionID, "")

	ctx := taskcontext.WithSessionID(context.Background(), sessionID)
	// Subsequent turn mentions "billing" which would match seg-1 if live query ran.
	got := runtime.relatedMemoryBlocksForContext(ctx, "check billing invoice reconciliation")
	if len(got) != 0 {
		t.Fatalf("empty frozen memory epoch fell back to live query: %+v", got)
	}
}
