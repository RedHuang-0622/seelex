package hubapp

import (
	"context"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/store"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

func TestHostEventJournalWritesAndReadsTheBoundProject(t *testing.T) {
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
	const sessionID = "s-project-journal"
	workspaces.BindSession(sessionID, workspace.ID)
	if err := stores.Router.AppendFrameworkEventWorkspace(context.Background(), "", sessionID, store.EventLogEntry{
		Seq: 1, Payload: []byte(`{"kind":"turn.started"}`),
	}); err != nil {
		t.Fatal(err)
	}
	journal := newHostEventJournal(stores.Router, func(sessionID string) string {
		if err := workspaces.Refresh(); err != nil {
			t.Fatalf("Refresh: %v", err)
		}
		if item, ok := workspaces.SessionWorkspace(sessionID); ok {
			return item.ID
		}
		return ""
	})

	seqs, err := journal.Append(context.Background(), []apphub.JournalEntry{{
		SessionID: sessionID, Kind: "turn.started", At: time.Now().UTC(), Payload: []byte(`{}`),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(seqs) != 1 || seqs[0] != 2 {
		t.Fatalf("seqs = %v", seqs)
	}
	projectRows, err := stores.Router.ReadFrameworkEventsWorkspace(context.Background(), workspace.ID, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(projectRows) != 1 || projectRows[0].Seq != 2 {
		t.Fatalf("project event rows = %+v", projectRows)
	}
	defaultRows, err := stores.Router.ReadFrameworkEventsWorkspace(context.Background(), "", sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(defaultRows) != 1 || defaultRows[0].Seq != 1 {
		t.Fatalf("legacy default-project rows changed: %+v", defaultRows)
	}
	if last, err := journal.LastSeq(context.Background(), sessionID); err != nil || last != 2 {
		t.Fatalf("LastSeq = %d/%v", last, err)
	}
	tail, err := journal.Tail(context.Background(), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tail) != 2 || tail[0].Seq != 1 || tail[1].Seq != 2 {
		t.Fatalf("merged tail = %+v", tail)
	}
}
