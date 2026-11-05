package tui

import (
	"encoding/json"
	"testing"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	kernelevent "github.com/RedHuang-0622/seelex/kernel/event"
)

func TestTUILiveTurnAndToolEventsApplyWithoutSnapshot(t *testing.T) {
	model := Model{snapshot: protocol.Snapshot{Session: protocol.SessionState{ID: "s-live"}}}
	started, _ := json.Marshal(contracthub.TurnStartedPayload{TurnID: "turn-1", Input: "hello"})
	if !model.applyLiveEvent(kernelevent.Event{
		SessionID: "s-live", Kind: kernelevent.EventKind(contracthub.HostEventTurnStarted), Payload: started,
	}) {
		t.Fatal("turn.started was not applied")
	}
	delta, _ := json.Marshal(contracthub.ItemDeltaPayload{TurnID: "turn-1", Delta: "world"})
	if !model.applyLiveEvent(kernelevent.Event{
		SessionID: "s-live", Kind: kernelevent.EventKind(contracthub.HostEventItemDelta), Payload: delta,
	}) {
		t.Fatal("item.delta was not applied")
	}
	tool, _ := json.Marshal(protocol.Message{
		ID: "tool-1", Role: "tool", Tool: &protocol.ToolCall{ID: "tool-1", Name: "bash"},
	})
	if !model.applyLiveEvent(kernelevent.Event{
		SessionID: "s-live", Kind: kernelevent.EventToolStarted, Payload: tool,
	}) {
		t.Fatal("tool.started was not applied")
	}
	if !model.snapshot.Chat.Running || model.snapshot.Chat.RequestID != "turn-1" {
		t.Fatalf("chat state = %+v", model.snapshot.Chat)
	}
	if len(model.snapshot.Conversation) != 3 {
		t.Fatalf("conversation = %+v", model.snapshot.Conversation)
	}
	if got := model.snapshot.Conversation[1].Content; got != "world" {
		t.Fatalf("streamed assistant content = %q", got)
	}
	if model.snapshot.Conversation[2].Tool == nil || model.snapshot.Conversation[2].Tool.Name != "bash" {
		t.Fatalf("tool event = %+v", model.snapshot.Conversation[2])
	}
}
