package hubapp

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

func TestLegacyEventReaderMergesBoundAndDefaultProjects(t *testing.T) {
	dataRoot := t.TempDir()
	stores, err := store.OpenStores(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer stores.Close()
	workspaces, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := workspaces.Create("ws", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	const sessionID = "s-project-legacy-read"
	workspaces.BindSession(sessionID, workspace.ID)

	write := func(projectID string, seq uint64, kind string) {
		t.Helper()
		payload, err := json.Marshal(contracthub.HostEvent{
			Kind: kind, At: time.Now().UTC(), Payload: json.RawMessage(`{}`),
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := stores.Router.AppendFrameworkEventWorkspace(context.Background(), projectID, sessionID,
			store.EventLogEntry{Seq: seq, Payload: payload}); err != nil {
			t.Fatal(err)
		}
	}
	write("", 1, contracthub.HostEventTurnStarted)
	write(workspace.ID, 2, contracthub.HostEventJobStarted)

	reader := newLegacyEventReader(stores.Router, func(id string) string {
		if err := workspaces.Refresh(); err != nil {
			t.Fatalf("Refresh: %v", err)
		}
		if item, ok := workspaces.SessionWorkspace(id); ok {
			return item.ID
		}
		return ""
	})
	tail, err := reader.Tail(context.Background(), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tail) != 2 || tail[0].Seq != 1 || tail[1].Seq != 2 ||
		tail[0].Kind != contracthub.HostEventTurnStarted ||
		tail[1].Kind != contracthub.HostEventJobStarted {
		t.Fatalf("merged legacy tail = %+v", tail)
	}
}
