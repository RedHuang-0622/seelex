package hubapp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/store"
	storeteamwork "github.com/RedHuang-0622/seelex/store/teamwork"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

func TestHubSubsessionReclaimerValidatesTeamOwnershipAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	if err := os.MkdirAll(storePath, 0o700); err != nil {
		t.Fatal(err)
	}
	stores, err := store.OpenStores(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer stores.Close()
	workspaces, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := workspaces.Create("team", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	const mainID = "main-team-close"
	const roleID = "role-team-close"
	const foreignID = "foreign-team-session"
	for _, sessionID := range []string{mainID, roleID, foreignID} {
		workspaces.BindSession(sessionID, workspace.ID)
		seedHubReclaimSession(t, stores, workspace.ID, sessionID)
	}
	key := dto.SessionKey{ProjectID: workspace.ID, SessionID: mainID}
	teamworkStore := storeteamwork.New(stores.Layout)
	if err := teamworkStore.WritePlan(key, storeteamwork.Plan{
		TeamID: "team-close", Version: 1,
		Members:    []storeteamwork.Member{{Role: "impl", RoleSessionID: roleID}},
		Milestones: []storeteamwork.Milestone{{ID: "m1", Name: "verify"}},
	}, 6); err != nil {
		t.Fatal(err)
	}
	if err := teamworkStore.AppendBinding(key, storeteamwork.Binding{
		WorkItem: "wi-1", Role: "impl", SessionID: roleID, At: time.Now().Unix(),
	}); err != nil {
		t.Fatal(err)
	}
	reclaimer, err := newHubSubsessionReclaimer(teamworkStore, stores.Router, storePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := reclaimer.ReclaimSubsession(ctx, mainID, foreignID, "team_close"); err == nil {
		t.Fatal("foreign session must be rejected")
	}
	if got := hubReclaimSessionIDs(stores, workspace.ID); !containsSessionID(got, foreignID) {
		t.Fatalf("foreign session was deleted: %v", got)
	}
	if err := reclaimer.ReclaimSubsession(ctx, mainID, roleID, "team_close"); err != nil {
		t.Fatalf("reclaim role session: %v", err)
	}
	after := hubReclaimSessionIDs(stores, workspace.ID)
	if containsSessionID(after, roleID) || !containsSessionID(after, mainID) || !containsSessionID(after, foreignID) {
		t.Fatalf("sessions after reclaim = %v", after)
	}
	if err := workspaces.Refresh(); err != nil {
		t.Fatal(err)
	}
	if _, bound := workspaces.SessionWorkspace(roleID); bound {
		t.Fatal("reclaimed session binding must be removed")
	}
	if err := reclaimer.ReclaimSubsession(ctx, mainID, roleID, "team_close"); err != nil {
		t.Fatalf("idempotent retry: %v", err)
	}
	if err := reclaimer.ReclaimSubsession(ctx, mainID, mainID, "team_close"); err == nil {
		t.Fatal("main session must not reclaim itself")
	}
}

func seedHubReclaimSession(t *testing.T, stores *store.Stores, projectID, sessionID string) {
	t.Helper()
	at := time.Now().UTC()
	record := protocol.SessionRecord{
		Version: 3, ID: sessionID,
		Title: protocol.SessionTitle{Value: sessionID, Source: "first_request"},
		Conversation: protocol.ConversationRecord{Messages: []protocol.Message{{
			ID: "m-" + sessionID, Role: "user", Content: sessionID, EventSeq: 1,
		}}},
		UpdatedAt: at,
	}
	state, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := stores.Router.SaveCommitWorkspace(projectID, sessionID, store.Commit{
		State: state,
		Events: []protocol.TranscriptEvent{{
			Seq: 1, MessageID: "m-" + sessionID,
			Kind: protocol.TranscriptEventKindUserInput, Role: "user",
			Content: sessionID, CreatedAt: at,
		}},
	}); err != nil {
		t.Fatal(err)
	}
}

func hubReclaimSessionIDs(stores *store.Stores, projectID string) []string {
	items := stores.Router.ListWorkspace(projectID)
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.SessionID)
	}
	return ids
}

func containsSessionID(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}
