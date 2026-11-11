package tui

import (
	"encoding/json"
	"testing"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

func TestTUILiveTurnAndToolEventsApplyWithoutSnapshot(t *testing.T) {
	model := Model{snapshot: protocol.Snapshot{Session: protocol.SessionState{ID: "s-live"}}}
	started, _ := json.Marshal(contracthub.TurnStartedPayload{TurnID: "turn-1", Input: "hello"})
	if !model.applyLiveEvent(protocol.Event{
		SessionID: "s-live", Kind: protocol.EventKind(contracthub.HostEventTurnStarted), Payload: started,
	}) {
		t.Fatal("turn.started was not applied")
	}
	delta, _ := json.Marshal(contracthub.ItemDeltaPayload{TurnID: "turn-1", Delta: "world"})
	if !model.applyLiveEvent(protocol.Event{
		SessionID: "s-live", Kind: protocol.EventKind(contracthub.HostEventItemDelta), Payload: delta,
	}) {
		t.Fatal("item.delta was not applied")
	}
	tool, _ := json.Marshal(protocol.Message{
		ID: "tool-1", Role: "tool", Tool: &protocol.ToolCall{ID: "tool-1", Name: "bash"},
	})
	if !model.applyLiveEvent(protocol.Event{
		SessionID: "s-live", Kind: protocol.EventToolStarted, Payload: tool,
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

func TestTUILiveBoardChangedComposesWorkTable(t *testing.T) {
	model := Model{snapshot: protocol.Snapshot{Session: protocol.SessionState{ID: "s-board"}}}
	payload, _ := json.Marshal(protocol.BoardChanged{
		SessionID: "s-board", Board: protocol.BoardTodo, Revision: 1,
		Mutation: protocol.BoardMutationReset,
		Rows:     []protocol.WorkItem{{ID: "todo:1", Task: "todo", Status: "doing"}},
	})
	if !model.applyLiveEvent(protocol.Event{
		SessionID: "s-board", Kind: protocol.EventBoardChanged, Payload: payload,
	}) {
		t.Fatal("board.changed was not applied")
	}
	payload, _ = json.Marshal(protocol.BoardChanged{
		SessionID: "s-board", Board: protocol.BoardTask, Revision: 2,
		Mutation: protocol.BoardMutationReset,
		Rows:     []protocol.WorkItem{{ID: "task:1", Task: "task", Status: "running"}},
	})
	if !model.applyLiveEvent(protocol.Event{
		SessionID: "s-board", Kind: protocol.EventBoardChanged, Payload: payload,
	}) {
		t.Fatal("task board.changed was not applied")
	}
	if len(model.snapshot.Runtime.WorkTable) != 2 ||
		model.snapshot.Runtime.WorkTable[0].ID != "todo:1" ||
		model.snapshot.Runtime.WorkTable[1].ID != "task:1" {
		t.Fatalf("work table = %+v", model.snapshot.Runtime.WorkTable)
	}
}

func TestTUISnapshotComposesDomainBoardsAndResetsSessionState(t *testing.T) {
	model := Model{snapshot: protocol.Snapshot{
		Session: protocol.SessionState{ID: "s-cold"},
		Runtime: protocol.RuntimeState{Boards: []protocol.BoardSnapshot{
			{
				SessionID: "s-cold", Board: protocol.BoardTask, Revision: 1,
				Rows: []protocol.WorkItem{{ID: "task:1", Task: "cold", Status: "running"}},
			},
			{
				SessionID: "s-cold", Board: protocol.BoardTodo, Revision: 1,
				Rows: []protocol.WorkItem{{ID: "todo:1", Task: "cold", Status: "pending"}},
			},
		}},
	}}
	model.composeSnapshotBoards(&model.snapshot)
	if len(model.snapshot.Runtime.WorkTable) != 2 ||
		model.snapshot.Runtime.WorkTable[0].ID != "todo:1" ||
		model.snapshot.Runtime.WorkTable[1].ID != "task:1" {
		t.Fatalf("cold work table = %+v", model.snapshot.Runtime.WorkTable)
	}
	if len(model.boards) != 2 {
		t.Fatalf("cold boards = %+v", model.boards)
	}

	next := protocol.Snapshot{Session: protocol.SessionState{ID: "s-next"}}
	model.composeSnapshotBoards(&next)
	if len(model.boards) != 0 {
		t.Fatalf("session switch retained stale boards: %+v", model.boards)
	}
}

// TestTUILiveMessageDeltaDecodesPublishedWireShape 钉住 message.delta 的本地解码
// 形状：messageDeltaPayload 是唯一消费点的窄声明，json tag 必须与发布端
// （application → kernel/event.MessageDelta 别名）逐字一致——漂移从这里先红。
func TestTUILiveMessageDeltaDecodesPublishedWireShape(t *testing.T) {
	model := Model{snapshot: protocol.Snapshot{Session: protocol.SessionState{ID: "s-delta"}}}
	payload, _ := json.Marshal(map[string]any{
		"message_id": "m-1", "delta": "streamed", "reasoning_content": "thinking",
	})
	if !model.applyLiveEvent(protocol.Event{
		SessionID: "s-delta", Kind: protocol.EventMessageDelta, Payload: payload,
	}) {
		t.Fatal("message.delta was not applied")
	}
	messages := model.snapshot.Conversation
	if len(messages) != 1 {
		t.Fatalf("conversation = %+v", messages)
	}
	if messages[0].ID != "m-1" || messages[0].Content != "streamed" ||
		messages[0].ReasoningContent != "thinking" {
		t.Fatalf("delta decode = %+v", messages[0])
	}
}
