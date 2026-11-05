package sessiondapp

import (
	"encoding/json"
	"testing"

	kernelevent "github.com/RedHuang-0622/seelex/kernel/event"
)

func TestEncodeApplicationEventPreservesPayloadObject(t *testing.T) {
	raw, err := encodeApplicationEvent(kernelevent.Event{
		Kind:      kernelevent.EventToolStarted,
		Revision:  7,
		RequestID: "turn-1",
		Payload:   json.RawMessage(`{"id":"tool-1","content":""}`),
	})
	if err != nil {
		t.Fatalf("encodeApplicationEvent: %v", err)
	}
	var envelope struct {
		Kind      string          `json:"kind"`
		Revision  uint64          `json:"revision"`
		RequestID string          `json:"request_id"`
		Payload   json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("decode encoded envelope: %v", err)
	}
	if envelope.Kind != "tool.started" || envelope.Revision != 7 || envelope.RequestID != "turn-1" {
		t.Fatalf("envelope = %+v", envelope)
	}
	if string(envelope.Payload) != `{"id":"tool-1","content":""}` {
		t.Fatalf("application payload was re-encoded as %s", envelope.Payload)
	}
}

func TestForwardApplicationEventsIncludesSnapshotBoundary(t *testing.T) {
	if !forwardApplicationEventKind(kernelevent.EventSnapshotChanged) {
		t.Fatal("snapshot.changed must cross sessiond→hub→frontend as the structural boundary")
	}
}

func TestForwardApplicationEventsIncludesLiveConversation(t *testing.T) {
	for _, kind := range []kernelevent.EventKind{
		kernelevent.EventMessageAdded,
		kernelevent.EventMessageDelta,
		kernelevent.EventChatChanged,
	} {
		if !forwardApplicationEventKind(kind) {
			t.Errorf("%s must cross sessiond→hub→frontend; raw turn events are not the application queue owner", kind)
		}
	}
}
