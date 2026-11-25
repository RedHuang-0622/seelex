package hubapp

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

func TestMigrateLegacyEmptyProjectDataMergesEventsAndMetaIdempotently(t *testing.T) {
	dataRoot := t.TempDir()
	ctx := context.Background()

	workspaces, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatalf("NewRepoWithStore: %v", err)
	}
	ws, err := workspaces.Create("proj", t.TempDir(), "")
	if err != nil {
		t.Fatalf("Create workspace: %v", err)
	}
	sessionID := "session-m1-merge"
	if err := workspaces.BindSession(sessionID, ws.ID); err != nil {
		t.Fatalf("BindSession: %v", err)
	}

	stores, err := store.OpenStores(dataRoot)
	if err != nil {
		t.Fatalf("OpenStores: %v", err)
	}
	// Seed target session directory so it exists under the bound project.
	if err := stores.Router.AppendFrameworkEventWorkspace(ctx, ws.ID, sessionID, store.EventLogEntry{
		Seq:     2,
		Payload: []byte(`{"kind":"turn_end"}`),
	}); err != nil {
		t.Fatalf("AppendFrameworkEventWorkspace target: %v", err)
	}
	// Seed legacy empty-project framework-events.json (seq 1 and duplicate seq 2).
	if err := stores.Router.AppendFrameworkEventWorkspace(ctx, "", sessionID, store.EventLogEntry{
		Seq:     1,
		Payload: []byte(`{"kind":"turn_start"}`),
	}); err != nil {
		t.Fatalf("AppendFrameworkEventWorkspace legacy 1: %v", err)
	}
	if err := stores.Router.AppendFrameworkEventWorkspace(ctx, "", sessionID, store.EventLogEntry{
		Seq:     2,
		Payload: []byte(`{"kind":"turn_end"}`),
	}); err != nil {
		t.Fatalf("AppendFrameworkEventWorkspace legacy 2: %v", err)
	}

	metaStore := store.NewSessionMetaStore(stores.Router)
	if _, err := metaStore.Set("", sessionID, store.SessionDisplayMeta{Pinned: true, Alias: "legacy-alias"}); err != nil {
		t.Fatalf("Set legacy meta: %v", err)
	}
	if _, err := metaStore.SetPermissionProfile("", sessionID, "auto_high"); err != nil {
		t.Fatalf("SetPermissionProfile legacy: %v", err)
	}
	if err := stores.Router.Close(); err != nil {
		t.Fatalf("Close stores: %v", err)
	}

	report, err := MigrateLegacyEmptyProjectData(ctx, dataRoot)
	if err != nil {
		t.Fatalf("MigrateLegacyEmptyProjectData: %v", err)
	}
	if report.MergedEventFiles != 1 || report.MergedEventEntries != 2 || report.MigratedSessionMeta != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}

	// Verify target framework-events.json has seq 1, 2 deduplicated and sorted.
	verifyStores, err := store.OpenStores(dataRoot)
	if err != nil {
		t.Fatalf("OpenStores verify: %v", err)
	}
	defer func() { _ = verifyStores.Router.Close() }()

	gotEvents, err := verifyStores.Router.ReadFrameworkEventsWorkspace(ctx, ws.ID, sessionID)
	if err != nil {
		t.Fatalf("ReadFrameworkEventsWorkspace: %v", err)
	}
	if len(gotEvents) != 2 || gotEvents[0].Seq != 1 || gotEvents[1].Seq != 2 {
		t.Fatalf("merged events = %+v, want seq [1, 2]", gotEvents)
	}

	// Verify legacy file is preserved and marker exists.
	legacyDir := filepath.Join(dataRoot, "sessions-json", "project-"+storeroot.Hash(""), "session-"+storeroot.Hash(sessionID))
	if _, err := os.Stat(filepath.Join(legacyDir, "framework-events.json")); err != nil {
		t.Fatalf("legacy framework-events.json must be preserved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(legacyDir, "framework-events.json.migrated")); err != nil {
		t.Fatalf("migration marker missing: %v", err)
	}

	// Verify session-meta.json migrated to bound project and backed up in empty project.
	verifyMeta := store.NewSessionMetaStore(verifyStores.Router)
	gotMeta, err := verifyMeta.Meta(ws.ID)
	if err != nil {
		t.Fatalf("Meta(ws.ID): %v", err)
	}
	if !gotMeta[sessionID].Pinned || gotMeta[sessionID].Alias != "legacy-alias" || gotMeta[sessionID].PermissionProfile != "auto_high" {
		t.Fatalf("migrated meta = %+v", gotMeta[sessionID])
	}
	emptyBak := filepath.Join(dataRoot, "sessions-json", "project-"+storeroot.Hash(""), "session-meta.json.bak")
	if _, err := os.Stat(emptyBak); err != nil {
		t.Fatalf("session-meta.json.bak missing: %v", err)
	}

	// Second run must be completely idempotent.
	report2, err := MigrateLegacyEmptyProjectData(ctx, dataRoot)
	if err != nil {
		t.Fatalf("MigrateLegacyEmptyProjectData 2nd run: %v", err)
	}
	if report2.MergedEventFiles != 0 || report2.MergedEventEntries != 0 || report2.MigratedSessionMeta != 0 {
		t.Fatalf("2nd run should be no-op, got %+v", report2)
	}
}
