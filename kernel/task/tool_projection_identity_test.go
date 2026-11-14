package task_context

import (
	"fmt"
	"testing"

	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

func TestToolProjectionIdentityUsesTranscriptCoordinates(t *testing.T) {
	const sessionID = "session-tool-identity"
	coordinator := providerContentCoordinator()
	coordinator.currentSessionID = func() string { return sessionID }
	calls := []model.TranscriptToolCall{
		{ID: "call-real-0", Name: "bash", Arguments: `{"command":"pwd"}`},
		{ID: "call-real-1", Name: "bash", Arguments: `{"command":"git status"}`},
	}

	coordinator.stateMu.Lock()
	state := coordinator.sessionStateLocked(sessionID)
	event := coordinator.appendTranscriptEventLocked(state, model.TranscriptEvent{
		Role: "assistant", ToolCalls: calls,
	})
	state.pendingProviderCalls = append(state.pendingProviderCalls, calls...)
	coordinator.stateMu.Unlock()

	for index, call := range calls {
		got := coordinator.EnsureToolCallTranscriptLocked(sessionID, call.Name, fmt.Sprintf("hook-%d", index), call.Arguments)
		wantMessageID := fmt.Sprintf("message-%d-%d", event.Seq, index)
		if got.CallID != call.ID || got.MessageID != wantMessageID {
			t.Fatalf("call %d projection = %+v，want call_id=%q message_id=%q", index, got, call.ID, wantMessageID)
		}
	}

	result := coordinator.RecordToolTranscriptProjectionLocked(
		sessionID, "bash", "hook-0", calls[0].Arguments, "ok", nil,
	)
	if result.CallID != calls[0].ID || result.MessageID != fmt.Sprintf("message-%d", event.Seq+1) {
		t.Fatalf("tool result projection = %+v，want call_id=%q message_id=message-%d",
			result, calls[0].ID, event.Seq+1)
	}
}

func TestIdenticalConcurrentToolProjectionClaimsDistinctProviderCalls(t *testing.T) {
	const sessionID = "session-identical-tool-identity"
	coordinator := providerContentCoordinator()
	coordinator.currentSessionID = func() string { return sessionID }
	arguments := `{"command":"git diff -- application/conversation/turn_publication.go"}`
	calls := []model.TranscriptToolCall{
		{ID: "call-identical-0", Name: "bash", Arguments: arguments},
		{ID: "call-identical-1", Name: "bash", Arguments: arguments},
		{ID: "call-identical-2", Name: "bash", Arguments: arguments},
	}

	coordinator.stateMu.Lock()
	state := coordinator.sessionStateLocked(sessionID)
	event := coordinator.appendTranscriptEventLocked(state, model.TranscriptEvent{
		Role: "assistant", ToolCalls: calls,
	})
	state.pendingProviderCalls = append(state.pendingProviderCalls, calls...)
	coordinator.stateMu.Unlock()

	for index, call := range calls {
		hookID := fmt.Sprintf("tool-%d", index+1)
		got := coordinator.EnsureToolCallTranscriptLocked(sessionID, call.Name, hookID, call.Arguments)
		wantMessageID := fmt.Sprintf("message-%d-%d", event.Seq, index)
		if got.CallID != call.ID || got.MessageID != wantMessageID {
			t.Fatalf("call %d projection = %+v, want call_id=%q message_id=%q", index, got, call.ID, wantMessageID)
		}
	}
	for index, call := range calls {
		hookID := fmt.Sprintf("tool-%d", index+1)
		result := coordinator.RecordToolTranscriptProjectionLocked(
			sessionID, call.Name, hookID, call.Arguments, "ok", nil,
		)
		if result.CallID != call.ID {
			t.Fatalf("call %d result claimed %q, want %q", index, result.CallID, call.ID)
		}
	}
}
