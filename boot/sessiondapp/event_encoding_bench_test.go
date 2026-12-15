package sessiondapp

import (
	"encoding/json"
	"testing"

	kernelevent "github.com/RedHuang-0622/seelex/kernel/event"
)

func benchRawPayload() json.RawMessage {
	message := map[string]any{
		"id": "tool-1", "role": "tool", "content": string(make([]byte, 32*1024)),
	}
	raw, err := json.Marshal(message)
	if err != nil {
		panic(err)
	}
	return raw
}

func BenchmarkMarshalLivePayloadRaw(b *testing.B) {
	raw := benchRawPayload()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := marshalLivePayload(raw); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEncodeApplicationEventLargePayload(b *testing.B) {
	payload := benchRawPayload()
	event := kernelevent.Event{
		Kind:      kernelevent.EventToolCompleted,
		Revision:  7,
		RequestID: "turn-1",
		Payload:   payload,
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := encodeApplicationEvent(event); err != nil {
			b.Fatal(err)
		}
	}
}
