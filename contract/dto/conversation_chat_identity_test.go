package dto

import (
	"encoding/json"
	"testing"
)

func TestConversationChatIdentityWireShape(t *testing.T) {
	request, err := json.Marshal(ConversationChatRequest{
		Message: "hello", ClientMsgID: "client-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	var requestWire map[string]any
	if err := json.Unmarshal(request, &requestWire); err != nil {
		t.Fatal(err)
	}
	if requestWire["client_msg_id"] != "client-1" {
		t.Fatalf("request wire = %s", request)
	}

	receipt, err := json.Marshal(ChatReceipt{
		Accepted: true, SessionID: "session-1", ClientMsgID: "client-1",
		TurnID: "turn-1", Queued: true, QueueIndex: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	var receiptWire map[string]any
	if err := json.Unmarshal(receipt, &receiptWire); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{
		"client_msg_id": "client-1", "turn_id": "turn-1",
		"queued": true, "queue_index": float64(2),
	} {
		if receiptWire[key] != want {
			t.Fatalf("receipt[%s] = %#v, want %#v (wire %s)", key, receiptWire[key], want, receipt)
		}
	}
}
