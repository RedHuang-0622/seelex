package integration

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/application/assembly"
	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

func TestBoardChangedCarriesViewRevision(t *testing.T) {
	runtime := &fakeRuntime{todoItems: []dto.TodoItem{{
		Text: "write board test", Status: dto.TodoItemPending,
	}}}
	service := newTestService(t, &fakeEngine{}, withTestRuntime(runtime))
	service.ViewMu.Lock()
	service.Core.Snapshot.Revision = 41
	service.ViewMu.Unlock()
	subscription := componentsOf(service).Session.View.Subscribe(32)
	defer subscription.Close()

	if err := componentsOf(service).Execution.WorkItem.UpdateWorkItemStatus("todo:0", "doing"); err != nil {
		t.Fatalf("UpdateWorkItemStatus: %v", err)
	}
	deadline := time.After(3 * time.Second)
	for {
		select {
		case event := <-subscription.Events:
			if event.Kind != assembly.EventBoardChanged {
				continue
			}
			if event.Revision <= 41 {
				t.Fatalf("board.changed event revision = %d, want a view revision greater than 41 (board-local revision must stay inside the payload)", event.Revision)
			}
			return
		case <-deadline:
			t.Fatal("timed out waiting for board.changed")
		}
	}
}

func TestTodoMutationPublishesOnlyTodoBoard(t *testing.T) {
	runtime := &fakeRuntime{todoItems: []dto.TodoItem{{
		Text: "write board test", Status: dto.TodoItemPending,
	}}}
	service := newTestService(t, &fakeEngine{}, withTestRuntime(runtime))
	subscription := componentsOf(service).Session.View.Subscribe(32)
	defer subscription.Close()

	if err := componentsOf(service).Execution.WorkItem.UpdateWorkItemStatus("todo:0", "doing"); err != nil {
		t.Fatalf("UpdateWorkItemStatus: %v", err)
	}
	deadline := time.After(3 * time.Second)
	for {
		select {
		case event := <-subscription.Events:
			if event.Kind != assembly.EventBoardChanged {
				continue
			}
			var changed protocol.BoardChanged
			if err := json.Unmarshal(event.Payload, &changed); err != nil {
				t.Fatalf("decode board.changed: %v", err)
			}
			if changed.Board != protocol.BoardTodo || changed.Mutation != protocol.BoardMutationReset {
				t.Fatalf("board change = %+v", changed)
			}
			if len(changed.Rows) != 1 || changed.Rows[0].ID != "todo:0" ||
				changed.Rows[0].Status != "doing" {
				t.Fatalf("todo rows = %+v", changed.Rows)
			}
			return
		case <-deadline:
			t.Fatal("timed out waiting for board.changed")
		}
	}
}
