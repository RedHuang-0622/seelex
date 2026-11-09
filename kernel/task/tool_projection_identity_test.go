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
