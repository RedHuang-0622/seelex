package gui

import (
	"testing"

	"github.com/RedHuang-0622/seelex/driver/port"
)

func TestGUIEventProjectionMatchesSharedPushEnvelope(t *testing.T) {
	push := port.Push{
		Method:    port.PushEvent,
		SessionID: "s-event",
		Seq:       42,
		Params:    []byte(`{"payload":{"kind":"turn.started","at":"2026-11-04T10:00:00Z","payload":{"turn_id":"t-1"}}}`),
	}
	event, ok := eventOfPush(push)
	if !ok {
		t.Fatal("GUI 没有投影合法 event push")
	}
	if string(event.Kind) != "turn.started" || event.SessionID != push.SessionID ||
		event.Seq != push.Seq || event.DeliverySeq != push.Seq ||
		string(event.Payload) != `{"turn_id":"t-1"}` {
		t.Fatalf("GUI 投影与统一 envelope 不一致：%+v payload=%s", event, event.Payload)
	}
}

func TestGUIEventProjectionUnwrapsApplicationEvents(t *testing.T) {
	push := port.Push{
		Method: port.PushEvent, SessionID: "s-event", Seq: 43,
		Params: []byte(`{"payload":{"kind":"application.event","payload":{"kind":"tool.started","revision":9,"request_id":"turn-1","payload":{"id":"tool-1","role":"assistant","content":""}}}}`),
	}
	event, ok := eventOfPush(push)
	if !ok {
		t.Fatal("application.event 没有解成应用事件")
	}
	if string(event.Kind) != "tool.started" || event.Revision != 9 ||
		event.RequestID != "turn-1" || string(event.Payload) != `{"id":"tool-1","role":"assistant","content":""}` {
		t.Fatalf("application.event 投影错误：%+v payload=%s", event, event.Payload)
	}
}
