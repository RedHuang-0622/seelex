package hub

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestHostLiveEventValidateRejectsEmptyKindAndInvalidPayload(t *testing.T) {
	if err := (HostLiveEvent{Kind: " "}).Validate(); err == nil {
		t.Fatal("empty live event kind must be rejected")
	}
	if err := (HostLiveEvent{Kind: "item.delta", Payload: json.RawMessage(`{`)}).Validate(); err == nil {
		t.Fatal("invalid live event payload must be rejected")
	}
	if err := (HostLiveEvent{Kind: "item.delta", Payload: json.RawMessage(`{"delta":"x"}`)}).Validate(); err != nil {
		t.Fatalf("valid live event rejected: %v", err)
	}
}

func TestHostEventPublishWireCarriesSourceAndDeliverySeq(t *testing.T) {
	request := HostEventPublishParams{
		UPID: UPID{SessionID: "s-1", Epoch: 2, PID: 3, StartedAt: time.Unix(4, 0).UTC()},
		Events: []HostLiveEvent{{
			Kind: "tool.completed", SourceSeq: 41, At: time.Unix(5, 0).UTC(),
			Payload: json.RawMessage(`{"tool_call_id":"call-1"}`),
		}},
	}
	data, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("marshal publish request: %v", err)
	}
	if !json.Valid(data) {
		t.Fatalf("publish request is invalid JSON: %s", data)
	}

	result := HostEventPublishResult{Accepted: 1, DeliverySeq: []uint64{9}}
	data, err = json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal publish result: %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatalf("unmarshal publish result: %v", err)
	}
	if fields["accepted"] != float64(1) {
		t.Fatalf("accepted = %v", fields["accepted"])
	}
	if seqs, ok := fields["delivery_seq"].([]any); !ok || len(seqs) != 1 || seqs[0] != float64(9) {
		t.Fatalf("delivery_seq = %#v", fields["delivery_seq"])
	}
}

func TestSessionEventsParamsValidate(t *testing.T) {
	if err := (SessionEventsParams{}).Validate(); !errors.Is(err, ErrMissingSessionID) {
		t.Fatalf("missing session error = %v", err)
	}
	if err := (SessionEventsParams{SessionID: "s-1", Limit: -1}).Validate(); !errors.Is(err, ErrInvalidReadLimit) {
		t.Fatalf("negative limit error = %v", err)
	}
	if err := (SessionEventsParams{SessionID: "s-1"}).Validate(); err != nil {
		t.Fatalf("valid params rejected: %v", err)
	}
}

func TestSessionEventsResultWireKeepsSourceSeq(t *testing.T) {
	result := SessionEventsResult{
		SessionID: "s-1",
		Events: []SessionEventRow{{
			SourceSeq: 12,
			Kind:      "tool_output",
			Payload:   json.RawMessage(`{"seq":12}`),
		}},
		NextAfterSeq: 12,
		HasMore:      true,
	}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal session events result: %v", err)
	}
	var decoded SessionEventsResult
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal session events result: %v", err)
	}
	if decoded.Events[0].SourceSeq != 12 || decoded.NextAfterSeq != 12 || !decoded.HasMore {
		t.Fatalf("decoded result = %+v", decoded)
	}
}
