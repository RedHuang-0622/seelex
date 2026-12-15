package view_state

import (
	"encoding/json"
	"testing"

	session "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/state"
)

// TestRuntimeViewMatchesSnapshotRuntimeWithoutAnnotation 钉住 P1-3 只读投影
// 复用：live 事件发布用的 RuntimeView 与整份 Snapshot 的 Revision/Runtime
// 值一致，但不触发会话注释阶段，也不深拷贝会话正文与目录行。
func TestRuntimeViewMatchesSnapshotRuntimeWithoutAnnotation(t *testing.T) {
	units := session.NewDomain()
	defer units.Close()
	core := state.New(contract.Dependencies{})
	core.Snapshot = protocol.Snapshot{
		Revision: 41,
		Session:  protocol.SessionState{ID: "view"},
		Chat:     protocol.ChatState{Running: true},
		Sessions: []protocol.SessionInfo{{ID: "view", Name: "view"}},
		Conversation: []protocol.Message{{
			ID: "m1", Role: "assistant", Content: "hello",
		}},
		Runtime: protocol.RuntimeState{
			Model:    "test-model",
			Provider: "test-provider",
			TodoItems: []dto.TodoItem{{
				Text: "Ship P1-3", Status: dto.TodoItemPending,
			}},
		},
	}
	annotations := 0
	boards := []protocol.BoardSnapshot{{
		SessionID: "view", Board: protocol.BoardTodo, Payload: json.RawMessage(`{"rows":[]}`),
	}}
	application := NewSnapshotApplication(NewCoordinator(Deps{Core: core, Units: units}), SnapshotDeps{
		Annotate: func(_ string, messages []protocol.Message, _ bool) []protocol.Message {
			annotations++
			messages[0].Content = "annotated"
			return messages
		},
		Boards: func(string) []protocol.BoardSnapshot { return boards },
	})

	snapshot, err := application.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	annotationsAfterSnapshot := annotations

	revision, runtime, err := application.RuntimeView()
	if err != nil {
		t.Fatalf("RuntimeView: %v", err)
	}
	if revision != snapshot.Revision {
		t.Fatalf("RuntimeView revision = %d, Snapshot revision = %d", revision, snapshot.Revision)
	}
	if annotations != annotationsAfterSnapshot {
		t.Fatalf("RuntimeView triggered conversation annotation (%d -> %d)", annotationsAfterSnapshot, annotations)
	}
	gotRuntime, _ := json.Marshal(runtime)
	wantRuntime, _ := json.Marshal(snapshot.Runtime)
	if string(gotRuntime) != string(wantRuntime) {
		t.Fatalf("RuntimeView runtime = %s\nSnapshot runtime  = %s", gotRuntime, wantRuntime)
	}
	if len(runtime.Boards) != 1 || runtime.Boards[0].Board != protocol.BoardTodo {
		t.Fatalf("RuntimeView board projection = %+v", runtime.Boards)
	}
}

func TestRuntimeViewUnavailableWithoutCoordinator(t *testing.T) {
	if _, _, err := (*SnapshotApplication)(nil).RuntimeView(); err == nil {
		t.Fatal("nil SnapshotApplication must error")
	}
}
