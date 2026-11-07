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

func TestTUILiveBoardChangedComposesWorkTable(t *testing.T) {
	model := Model{snapshot: protocol.Snapshot{Session: protocol.SessionState{ID: "s-board"}}}
	payload, _ := json.Marshal(protocol.BoardChanged{
		SessionID: "s-board", Board: protocol.BoardTodo, Revision: 1,
		Mutation: protocol.BoardMutationReset,
		Rows:     []protocol.WorkItem{{ID: "todo:1", Task: "todo", Status: "doing"}},
	})
	if !model.applyLiveEvent(kernelevent.Event{
		SessionID: "s-board", Kind: kernelevent.EventBoardChanged, Payload: payload,
	}) {
		t.Fatal("board.changed was not applied")
	}
	payload, _ = json.Marshal(protocol.BoardChanged{
		SessionID: "s-board", Board: protocol.BoardTask, Revision: 2,
		Mutation: protocol.BoardMutationReset,
		Rows:     []protocol.WorkItem{{ID: "task:1", Task: "task", Status: "running"}},
	})
	if !model.applyLiveEvent(kernelevent.Event{
		SessionID: "s-board", Kind: kernelevent.EventBoardChanged, Payload: payload,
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
