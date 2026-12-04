package sessiondapp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/store"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// TestRunSessionAssemblyRestoresTaskStateAcrossTwoGenerations drives the real
// session assembly against one durable data root. It verifies that the task
// aggregate, not chat prose or a transient registry, survives two sessiond
// generations without changing todo order, ids, status, or batch identity.
func TestRunSessionAssemblyRestoresTaskStateAcrossTwoGenerations(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	t.Setenv("SEELEX_PLUGINS", filepath.Join("..", "..", "plugins"))
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	if err := os.MkdirAll(storePath, 0o700); err != nil {
		t.Fatal(err)
	}
	const sessionID = "sess-task-recovery"
	const batchID = "batch-task-recovery"

	workspaces, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := workspaces.Create("task-recovery", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	workspaces.BindSession(sessionID, workspace.ID)
	seedPersistedSession(t, dataRoot, workspace.ID, sessionID)

	first, err := RunSessionAssembly(storePath, sessionID, "")
	if err != nil {
		t.Fatalf("first RunSessionAssembly: %v", err)
	}
	first.Runtime.SwitchSessionTasks(sessionID, nil)
	first.Runtime.SetCurrentTaskBatch(sessionID, batchID)
	for _, spec := range []dto.TaskSpec{
		{ID: "todo:recovery-1", Key: "todo:recovery-1", Phase: dto.TaskPhaseTasklist, Task: "first", Kind: "todo", BatchID: batchID},
		{ID: "todo:recovery-2", Key: "todo:recovery-2", Phase: dto.TaskPhaseTasklist, Task: "second", Kind: "todo", BatchID: batchID},
		{ID: "task:recovery-1", Key: "task:recovery-1", Phase: dto.TaskPhaseTask, Task: "durable task", Kind: "task", BatchID: batchID},
	} {
		if _, _, err := first.Runtime.TaskAddFor(sessionID, spec); err != nil {
			t.Fatalf("TaskAddFor(%s): %v", spec.ID, err)
		}
	}
	if _, err := first.Runtime.TaskSetStatusFor(sessionID, "todo:recovery-2", dto.TaskDoing, "recovery-test"); err != nil {
		t.Fatalf("TaskSetStatusFor: %v", err)
	}
	waitForTaskStateFile(t, dataRoot)
	first.Close()

	second := restoreAndAssertTasks(t, storePath, sessionID, batchID)
	second.Close()

	third := restoreAndAssertTasks(t, storePath, sessionID, batchID)
	third.Close()
}

func seedPersistedSession(t *testing.T, dataRoot, projectID, sessionID string) {
	t.Helper()
	at := time.Now().UTC()
	record := protocol.SessionRecord{
		Version: 3,
		ID:      sessionID,
		Title:   protocol.SessionTitle{Value: "task recovery", Source: "first_request"},
		Conversation: protocol.ConversationRecord{Messages: []protocol.Message{{
			ID: "seed-user", Role: "user", Content: "seed", EventSeq: 1,
		}}},
		UpdatedAt: at,
	}
	state, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	stores, err := store.OpenStores(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer stores.Close()
	if err := stores.Router.SaveCommitWorkspace(projectID, sessionID, store.Commit{
		State: state,
		Events: []protocol.TranscriptEvent{{
			Seq: 1, MessageID: "seed-user",
			Kind: protocol.TranscriptEventKindUserInput, Role: "user", Content: "seed", CreatedAt: at,
		}},
	}); err != nil {
		t.Fatal(err)
	}
}

func waitForTaskStateFile(t *testing.T, dataRoot string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, err := findRecordFile(dataRoot, "task-state.jsonl"); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("task-state.jsonl was not written within 5s")
}

func restoreAndAssertTasks(t *testing.T, storePath, sessionID, batchID string) *SessionAssembly {
	t.Helper()
	assembly, err := RunSessionAssembly(storePath, sessionID, "")
	if err != nil {
		t.Fatalf("RunSessionAssembly restore: %v", err)
	}
	todos := assembly.Runtime.TodoSnapshotFor(sessionID)
	if len(todos) != 2 || todos[0].Text != "first" || todos[1].Text != "second" {
		assembly.Close()
		t.Fatalf("restored todo order = %+v", todos)
	}
	if todos[0].Status != dto.TodoItemPending || todos[1].Status != dto.TodoItemDoing {
		assembly.Close()
		t.Fatalf("restored todo status = %+v", todos)
	}
	records := assembly.Runtime.TaskSnapshotFor(sessionID)
	byID := make(map[string]dto.TaskRecord, len(records))
	for _, record := range records {
		byID[record.ID] = record
	}
	for _, id := range []string{"todo:recovery-1", "todo:recovery-2", "task:recovery-1"} {
		if _, ok := byID[id]; !ok {
			assembly.Close()
			t.Fatalf("restored task registry missing %q: %+v", id, records)
		}
	}
	if task := byID["task:recovery-1"]; task.Status != dto.TaskPending || task.BatchID != batchID {
		assembly.Close()
		t.Fatalf("restored task identity = %+v", task)
	}
	if todo := byID["todo:recovery-2"]; todo.BatchID != batchID {
		assembly.Close()
		t.Fatalf("restored todo batch = %+v", todo)
	}
	return assembly
}
