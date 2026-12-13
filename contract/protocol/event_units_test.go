package model

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestCompleteEventUnitsSubsliceIsolationAndNonContiguousFallback(t *testing.T) {
	events := []TranscriptEvent{
		{Seq: 1, Role: "user", Content: "q1"},
		{Seq: 2, Role: "assistant", Content: "a1"},
		{Seq: 3, Role: "user", Content: "q2"},
		{Seq: 4, Role: "assistant", ToolCalls: []TranscriptToolCall{{ID: "c1", Name: "read"}}},
		{Seq: 5, Role: "tool", ToolCallID: "c1", Content: "ok"},
		{Seq: 6, Role: "assistant", Content: "a2"},
		{Seq: 7, Role: "user", Content: "q3"},
		// Invalid tool call (empty ID) skipped inside user unit, followed by assistant text.
		{Seq: 8, Role: "assistant", ToolCalls: []TranscriptToolCall{{ID: "", Name: "bad"}}},
		{Seq: 9, Role: "assistant", Content: "a3"},
		{Seq: 10, Role: "assistant", Content: "standalone"},
	}

	units := CompleteEventUnits(events)
	if len(units) != 4 {
		t.Fatalf("len(units) = %d, want 4", len(units))
	}
	wantSeqs := [][]uint64{
		{1, 2},
		{3, 4, 5, 6},
		{7, 9},
		{10},
	}
	for i, want := range wantSeqs {
		if len(units[i]) != len(want) {
			t.Fatalf("unit[%d] len = %d, want %d", i, len(units[i]), len(want))
		}
		for j, seq := range want {
			if units[i][j].Seq != seq {
				t.Fatalf("unit[%d][%d].Seq = %d, want %d", i, j, units[i][j].Seq, seq)
			}
		}
	}

	// Verify 3-index subslice capacity isolation: appending to units[0] must not overwrite events[2].
	_ = append(units[0], TranscriptEvent{Seq: 999, Role: "user", Content: "mutated"})
	if events[2].Seq != 3 || events[2].Content != "q2" {
		t.Fatalf("appending to unit[0] corrupted events[2]: %+v", events[2])
	}
}

func TestProjectConversationEventsIDsAndLazyAnsweredMap(t *testing.T) {
	events := []TranscriptEvent{
		{Seq: 1, Role: "user", Content: "hello"},
		{
			Seq:     2,
			Role:    "assistant",
			Content: "calling tools",
			ToolCalls: []TranscriptToolCall{
				{ID: "call-answered", Name: "read", Arguments: "{}"},
				{ID: "call-missing", Name: "write", Arguments: "{}"},
			},
		},
		{Seq: 3, Role: "tool", ToolCallID: "call-answered", Name: "read", Content: "done"},
	}

	msgs := ProjectConversationEvents(events, ConversationProjectionPolicy{})
	if len(msgs) != 5 {
		t.Fatalf("len(msgs) = %d, want 5", len(msgs))
	}
	wantIDs := []string{"message-1", "message-2", "message-2-0", "message-2-1", "message-3"}
	for i, want := range wantIDs {
		if msgs[i].ID != want {
			t.Fatalf("msgs[%d].ID = %q, want %q", i, msgs[i].ID, want)
		}
	}
	if msgs[2].Tool == nil || msgs[2].Tool.Status != dto.ToolEventSuccess {
		t.Fatalf("answered tool status = %+v, want success", msgs[2].Tool)
	}
	if msgs[3].Tool == nil || msgs[3].Tool.Status != dto.ToolEventUnknown {
		t.Fatalf("unanswered tool status = %+v, want unknown", msgs[3].Tool)
	}

	// No tool outputs at all: answered map stays nil, unanswered tool call still marked unknown.
	noAnswers := ProjectConversationEvents(events[:2], ConversationProjectionPolicy{})
	if len(noAnswers) != 4 || noAnswers[2].Tool.Status != dto.ToolEventUnknown || noAnswers[3].Tool.Status != dto.ToolEventUnknown {
		t.Fatalf("noAnswers = %+v, want both tool calls unknown", noAnswers)
	}
}
