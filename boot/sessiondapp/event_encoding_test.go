package sessiondapp

import (
	"encoding/json"
	"testing"

	kernelevent "github.com/RedHuang-0622/seelex/kernel/event"
)

// TestEncodeApplicationEventPreservesRawPayloadBytes 钉住 P1-3：载荷在应用
// EventHub 里已经编码过一次，LiveBridge 组装外层信封时不得再把它 compact /
// 重新序列化。带空白的 RawMessage 必须按原字节嵌入信封。
func TestEncodeApplicationEventPreservesRawPayloadBytes(t *testing.T) {
	payload := json.RawMessage(`{"id":"tool-1", "content":"line1\nline2","nested": {"a": 1}}`)
	raw, err := encodeApplicationEvent(kernelevent.Event{
		Kind:      kernelevent.EventToolStarted,
		Revision:  7,
		RequestID: "turn-1",
		Payload:   payload,
	})
	if err != nil {
		t.Fatalf("encodeApplicationEvent: %v", err)
	}
	want := `{"kind":"tool.started","revision":7,"request_id":"turn-1","payload":` + string(payload) + `}`
	if string(raw) != want {
		t.Fatalf("envelope re-encoded payload:\n got: %s\nwant: %s", raw, want)
	}
	if !json.Valid(raw) {
		t.Fatalf("encoded envelope is not valid JSON: %s", raw)
	}
}

// TestEncodeApplicationEventGoldenShape 钉住信封字段顺序、omitempty 与旧实现
// 字节级兼容（前端事件形状不得变化）。
func TestEncodeApplicationEventGoldenShape(t *testing.T) {
	cases := []struct {
		name  string
		event kernelevent.Event
		want  string
	}{
		{
			name: "full",
			event: kernelevent.Event{
				Kind:      kernelevent.EventToolCompleted,
				Revision:  12,
				RequestID: "turn-9",
				Payload:   json.RawMessage(`{"id":"tool-1","content":""}`),
			},
			want: `{"kind":"tool.completed","revision":12,"request_id":"turn-9","payload":{"id":"tool-1","content":""}}`,
		},
		{
			name: "snapshot boundary with zero revision and no payload",
			event: kernelevent.Event{
				Kind: kernelevent.EventSnapshotChanged,
			},
			want: `{"kind":"snapshot.changed"}`,
		},
		{
			name: "request id only",
			event: kernelevent.Event{
				Kind:      kernelevent.EventMessageAdded,
				RequestID: "req-1",
				Payload:   json.RawMessage(`null`),
			},
			want: `{"kind":"message.added","request_id":"req-1","payload":null}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := encodeApplicationEvent(tc.event)
			if err != nil {
				t.Fatalf("encodeApplicationEvent: %v", err)
			}
			if string(raw) != tc.want {
				t.Fatalf("envelope = %s\nwant     = %s", raw, tc.want)
			}
		})
	}
}

func TestEncodeApplicationEventRejectsInvalidRawPayload(t *testing.T) {
	if _, err := encodeApplicationEvent(kernelevent.Event{
		Kind:    kernelevent.EventToolCompleted,
		Payload: json.RawMessage(`{"broken":`),
	}); err == nil {
		t.Fatal("invalid raw payload must still fail like json.Marshal did")
	}
}

// TestMarshalLivePayloadReusesRawJSON 钉住 P1-3：publishLive / emitFact 收到
// 已编码的 json.RawMessage 时不得再 Marshal（会多一次整包校验+拷贝）；其它
// 类型仍按原样编码，nil / 非法 RawMessage 的错误语义与 json.Marshal 一致。
func TestMarshalLivePayloadReusesRawJSON(t *testing.T) {
	payload := json.RawMessage(`{"id":"tool-1",   "content":"x"}`)
	got, err := marshalLivePayload(payload)
	if err != nil {
		t.Fatalf("marshalLivePayload: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("raw payload was re-encoded:\n got: %s\nwant: %s", got, payload)
	}
	if len(got) > 0 && &got[0] != &payload[0] {
		t.Fatal("raw payload must be reused without reallocation")
	}

	encoded, err := marshalLivePayload(map[string]any{"turn_id": "turn-1"})
	if err != nil {
		t.Fatalf("marshalLivePayload(struct): %v", err)
	}
	if string(encoded) != `{"turn_id":"turn-1"}` {
		t.Fatalf("non-raw payload changed encoding: %s", encoded)
	}

	nilRaw, err := marshalLivePayload(json.RawMessage(nil))
	if err != nil {
		t.Fatalf("marshalLivePayload(nil RawMessage): %v", err)
	}
	if string(nilRaw) != "null" {
		t.Fatalf("nil RawMessage = %s, want null (json.Marshal semantics)", nilRaw)
	}

	if _, err := marshalLivePayload(json.RawMessage(`{"broken":`)); err == nil {
		t.Fatal("invalid RawMessage must return an error like json.Marshal")
	}
}
