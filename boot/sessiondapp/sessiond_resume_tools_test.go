package sessiondapp

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/store"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

func TestRunSessionAssemblyResumesPersistedHistoryBeforeRegister(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	t.Setenv("SEELEX_PLUGINS", filepath.Join("..", "..", "plugins"))
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	const sessionID = "s-persisted-tools"
	at := time.Now().UTC()
	record := protocol.SessionRecord{
		Version: 3, ID: sessionID,
		Title: protocol.SessionTitle{Value: "persisted", Source: "first_request"},
		Conversation: protocol.ConversationRecord{Messages: []protocol.Message{
			{ID: "m-1", Role: "user", Content: "time?", EventSeq: 1},
			{ID: "m-2", Role: "assistant", Tool: &protocol.ToolCall{
				ID: "call-1", Name: "get_time", Arguments: "{}",
				Result: `"2026-11-05 14:08:25"`, Status: dto.ToolEventSuccess,
			}, EventSeq: 2},
			{ID: "m-3", Role: "tool_result", Content: `"2026-11-05 14:08:25"`, Tool: &protocol.ToolCall{
				ID: "call-1", Name: "get_time", Result: `"2026-11-05 14:08:25"`,
				Status: dto.ToolEventSuccess,
			}, EventSeq: 3},
			{ID: "m-4", Role: "assistant", Content: "done", EventSeq: 4},
		}},
	}
	state, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	stores, err := store.OpenStores(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	workspaces, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := workspaces.Create("ws", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := stores.Router.SaveCommitWorkspace(workspace.ID, sessionID, store.Commit{
		State: state,
		Events: []protocol.TranscriptEvent{
			{Seq: 1, MessageID: "m-1", Kind: protocol.TranscriptEventKindUserInput, Role: "user", Content: "time?", CreatedAt: at},
			{Seq: 2, MessageID: "m-2-0", Kind: protocol.TranscriptEventKindToolCall, Role: "assistant", ToolCalls: []protocol.TranscriptToolCall{{ID: "call-1", Name: "get_time", Arguments: "{}"}}, CreatedAt: at},
			{Seq: 3, MessageID: "m-3", Kind: protocol.TranscriptEventKindToolOutput, Role: "tool", ToolCallID: "call-1", Name: "get_time", Content: `"2026-11-05 14:08:25"`, CreatedAt: at},
			{Seq: 4, MessageID: "m-4", Kind: protocol.TranscriptEventKindLLM, Role: "assistant", Content: "done", CreatedAt: at},
		},
	}); err != nil {
		t.Fatal(err)
	}
	workspaces.BindSession(sessionID, workspace.ID)
	if err := stores.Close(); err != nil {
		t.Fatal(err)
	}

	assembly, err := RunSessionAssembly(storePath, sessionID, "")
	if err != nil {
		t.Fatalf("RunSessionAssembly: %v", err)
	}
	defer assembly.Close()
	if assembly.Application.Core.Snapshot.Session.Draft {
		t.Fatal("persisted host session was assembled as a blank draft; tools and history stay invisible until another write")
	}
	snapshot, err := (sessionFrontendSnapshotter{service: assembly.Application}).FrontendSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Conversation) != 5 {
		t.Fatalf("resumed conversation rows = %d, want recovery notice + 4 durable rows: %+v", len(snapshot.Conversation), snapshot.Conversation)
	}
	if snapshot.Conversation[2].Tool == nil || snapshot.Conversation[2].Tool.Name != "get_time" ||
		snapshot.Conversation[3].Role != "tool_result" {
		t.Fatalf("resumed tool semantics missing: %+v", snapshot.Conversation)
	}
}
