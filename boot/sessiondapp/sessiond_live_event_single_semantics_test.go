package sessiondapp

import (
	"context"
	"encoding/json"
	"testing"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/host"
)

// TestEngineTurnRunnerFallbackUsesMessageDeltaOnly 钉住 goaL P1：即使宿主没有
// Application HostTurn（兼容 fallback），新生产路径也不能再生成 item.delta。
// 兼容旧前端由解码层负责，生产发送层只保留 message.delta。
func TestEngineTurnRunnerFallbackUsesMessageDeltaOnly(t *testing.T) {
	engine := &stubHostEngine{sessionID: "sess-live-single", reply: "AB"}
	port := host.NewEnginePort(nil, func(sessionID string) host.ReactorEngine {
		engine.sessionID = sessionID
		return engine
	}, nil, host.EnginePortDeps{})
	runner := &EngineTurnRunner{Engine: port}

	var events []contracthub.HostEvent
	if err := runner.RunTurn(context.Background(), "sess-live-single", "turn-live-single",
		"stream one body", func(event contracthub.HostEvent) { events = append(events, event) }); err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 {
		t.Fatal("fallback did not emit any live event")
	}
	for _, event := range events {
		if event.Kind == contracthub.HostEventItemDelta {
			t.Fatalf("new production fallback emitted legacy item.delta: %s", event.Payload)
		}
		if event.Kind != contracthub.HostEventApplication {
			continue
		}
		var envelope contracthub.ApplicationEventPayload
		if err := json.Unmarshal(event.Payload, &envelope); err != nil {
			t.Fatalf("application.event payload: %v", err)
		}
		if envelope.Kind != "message.delta" {
			continue
		}
		var delta struct {
			MessageID string `json:"message_id"`
			Delta     string `json:"delta"`
		}
		if err := json.Unmarshal(envelope.Payload, &delta); err != nil {
			t.Fatalf("message.delta payload: %v", err)
		}
		if delta.MessageID == "" || delta.Delta == "" {
			t.Fatalf("message.delta must carry stable message identity and body: %+v", delta)
		}
		return
	}
	t.Fatalf("fallback did not emit Application message.delta: %+v", events)
}
