package hubapp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/store"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

func TestHubEditForkWritesChildInBoardScopeAndBindsWorkspace(t *testing.T) {
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	stores, err := store.OpenStores(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stores.Close() })
	workspaces, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := workspaces.Create("ws-a", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	parentID := "s-parent"
	at := time.Now().UTC()
	record := protocol.SessionRecord{
		Version: 3, ID: parentID,
		Title: protocol.SessionTitle{Value: "parent", Source: "first_request"},
		Conversation: protocol.ConversationRecord{Messages: []protocol.Message{
			{ID: "m-1", Role: "user", Content: "edit me"},
			{ID: "m-2", Role: "assistant", Content: "old answer"},
		}},
	}
	state, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := stores.Router.SaveCommitWorkspace(workspace.ID, parentID, store.Commit{
		State: state,
		Events: []protocol.TranscriptEvent{
			{Seq: 1, MessageID: "m-1", Kind: protocol.TranscriptEventKindUserInput, Role: "user", Content: "edit me", CreatedAt: at},
			{Seq: 2, MessageID: "m-2", Kind: protocol.TranscriptEventKindLLM, Role: "assistant", Content: "old answer", CreatedAt: at.Add(time.Second)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	workspaces.BindSession(parentID, workspace.ID)

	owner, err := newHubEditForkFromStores(stores, storePath)
	if err != nil {
		t.Fatal(err)
	}
	childID := "fork_child"
	if err := owner.CreateFork(context.Background(), parentID, childID, protocol.ForkRequest{EventSeq: 2}); err != nil {
		t.Fatalf("CreateFork: %v", err)
	}
	rows, err := stores.Router.LoadEventRangeWorkspace(workspace.ID, childID, 1, ^uint64(0))
	if err != nil {
		t.Fatalf("read child transcript: %v", err)
	}
	if len(rows) != 2 || rows[0].Content != "edit me" || rows[1].Content != "old answer" {
		t.Fatalf("child transcript = %+v", rows)
	}
	refreshed, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	bound, ok := refreshed.SessionWorkspace(childID)
	if !ok || bound.ID != workspace.ID {
		t.Fatalf("child workspace binding = %+v/%v, want %s", bound, ok, workspace.ID)
	}
}
