package hub_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestPublishHostLiveEventsAddsSourceSeqWithoutJournal(t *testing.T) {
	fanout := newFanout(8)
	sub := registerObserver(t, fanout, contracthub.Observation{
		ObserverID: "obs-live", DriverID: "test", Kind: "test", QueueCap: 8,
	})
	upid := contracthub.UPID{
		SessionID: pushTestSession, Epoch: 2, PID: 3, StartedAt: time.Unix(4, 0).UTC(),
	}.Normalize()
	result, err := apphub.PublishHostLiveEvents(context.Background(), fanout, upid,
		[]contracthub.HostLiveEvent{{
			Kind: "tool.completed", SourceSeq: 41,
			Payload: json.RawMessage(`{"tool_call_id":"call-1"}`),
		}}, time.Unix(5, 0).UTC())
	if err != nil {
		t.Fatalf("PublishHostLiveEvents: %v", err)
	}
	if result.Accepted != 1 || len(result.DeliverySeq) != 1 || result.DeliverySeq[0] != 1 {
		t.Fatalf("result = %+v", result)
	}
	synced := nextFrame(t, sub)
	if synced.Method != contracthub.MethodSynced {
		t.Fatalf("first frame = %q, want synced", synced.Method)
	}
	frame := nextFrame(t, sub)
	if frame.Method != contracthub.MethodEvent {
		t.Fatalf("frame method = %q", frame.Method)
	}
	params, ok := frame.Params.(apphub.EventParams)
	if !ok {
		t.Fatalf("params type = %T", frame.Params)
	}
	if params.SourceSeq != 41 || params.Seq != 1 {
		t.Fatalf("params = %+v", params)
	}
	var hostEvent contracthub.HostEvent
	if err := json.Unmarshal(params.Payload, &hostEvent); err != nil {
		t.Fatalf("decode host event: %v", err)
	}
	if hostEvent.Kind != "tool.completed" {
		t.Fatalf("host event = %+v", hostEvent)
	}
	if last := fanout.LastSeq(pushTestSession); last != 1 {
		t.Fatalf("LastSeq = %d", last)
	}
}

func TestPublishHostLiveEventsValidatesWholeBatchBeforePublishing(t *testing.T) {
	fanout := newFanout(8)
	upid := contracthub.UPID{SessionID: pushTestSession}.Normalize()
	_, err := apphub.PublishHostLiveEvents(context.Background(), fanout, upid,
		[]contracthub.HostLiveEvent{
			{Kind: "valid"},
			{Kind: ""},
		}, time.Now())
	var failure *apphub.HostPublishFailure
	if !errors.As(err, &failure) || failure.Kind != apphub.HostPublishInvalidEvent || failure.Index != 1 {
		t.Fatalf("failure = %#v err=%v", failure, err)
	}
	if fanout.LastSeq(pushTestSession) != 0 {
		t.Fatal("invalid batch published a prefix")
	}
}
