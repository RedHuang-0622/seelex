package headless

import (
	"testing"

	"github.com/RedHuang-0622/seelex/driver/port"
)

func TestHeadlessEventProjectionMatchesSharedPushEnvelope(t *testing.T) {
	push := port.Push{
		Method:    port.PushEvent,
		SessionID: "s-event",
		Seq:       42,
		Params:    []byte(`{"payload":{"kind":"turn.started","at":"2026-11-04T10:00:00Z","payload":{"turn_id":"t-1"}}}`),
	}
	event, ok := headlessEventOfPush(push)
	if !ok {
		t.Fatal("headless 没有投影合法 event push")
	}
	if string(event.Kind) != "turn.started" || event.SessionID != push.SessionID ||
		event.Seq != push.Seq || event.DeliverySeq != push.Seq ||
		string(event.Payload) != `{"turn_id":"t-1"}` {
		t.Fatalf("headless 投影与统一 envelope 不一致：%+v payload=%s", event, event.Payload)
	}
}
