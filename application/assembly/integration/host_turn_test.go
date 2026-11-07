package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract"
	kernelevent "github.com/RedHuang-0622/seelex/kernel/event"
)

func TestRunHostTurnReusesApplicationTurnAndCommit(t *testing.T) {
	sessions := &trackingSessions{}
	service := newTestService(t, &fakeEngine{}, withTestSessions(sessions))
	sessionID := viewSnapshot(t, componentsOf(service).Session.Snapshot).Session.ID

	err := service.RunHostTurn(
		context.Background(), sessionID, "host-turn-1", "hello host",
		func(_ context.Context, gotSessionID, input string, onChunk func(string)) (string, error) {
			if gotSessionID != sessionID || input != "hello host" {
				t.Fatalf("stream got session=%q input=%q", gotSessionID, input)
			}
			onChunk("host reply")
			return "host reply", nil
		},
	)
	if err != nil {
		t.Fatalf("RunHostTurn: %v", err)
	}

	snapshot := viewSnapshot(t, componentsOf(service).Session.Snapshot)
	if len(snapshot.Conversation) < 2 {
		t.Fatalf("conversation = %+v", snapshot.Conversation)
	}
	if snapshot.Conversation[0].Role != "user" || snapshot.Conversation[0].Content != "hello host" {
		t.Fatalf("first row = %+v", snapshot.Conversation[0])
	}
	if snapshot.Conversation[1].Role != "assistant" || snapshot.Conversation[1].Content != "host reply" {
		t.Fatalf("second row = %+v", snapshot.Conversation[1])
	}

	sessions.mu.Lock()
	saved := append([]string(nil), sessions.savedIDs...)
	sessions.mu.Unlock()
	if len(saved) == 0 || saved[len(saved)-1] != sessionID {
		t.Fatalf("host turn did not commit through application persistence: saved=%v want=%s", saved, sessionID)
	}
}

func TestRunHostTurnPersistsToolBoundaryBeforeNextIteration(t *testing.T) {
	sessions := &draftSnapshotSessions{}
	service := newTestService(t, &fakeEngine{}, withTestSessions(sessions))
	sessionID := viewSnapshot(t, componentsOf(service).Session.Snapshot).Session.ID
	projection := componentsOf(service).Conversation.TurnProjection

	err := service.RunHostTurn(
		context.Background(), sessionID, "host-tool-turn", "run a tool",
		func(ctx context.Context, gotSessionID, input string, onChunk func(string)) (string, error) {
			projection.Start(ctx, "read_file", "call-host-1", `{"path":"x"}`)
			projection.Complete(ctx, "read_file", "call-host-1", `{"path":"x"}`, "ok", nil, time.Millisecond, nil)
			if err := projection.BoundaryError(gotSessionID); err != nil {
				return "", err
			}
			onChunk("finished")
			return "finished", nil
		},
	)
	if err != nil {
		t.Fatalf("RunHostTurn: %v", err)
	}
	calls := sessions.snapshotCalls()
	if len(calls) == 0 {
		t.Fatal("tool boundary did not persist a draft suffix")
	}
	if calls[0][len(calls[0])-1].Role == "" {
		t.Fatalf("draft call has no rows: %+v", calls[0])
	}
}

type failingLivePublisher struct {
	calls []kernelevent.EventKind
}

func (publisher *failingLivePublisher) PublishLive(event kernelevent.Event) error {
	publisher.calls = append(publisher.calls, event.Kind)
	if event.Kind == kernelevent.EventToolCompleted {
		return errors.New("lane unavailable")
	}
	return nil
}

func TestRunHostTurnStopsBoundaryWhenLivePublishFails(t *testing.T) {
	sessions := &draftSnapshotSessions{}
	live := &failingLivePublisher{}
	service := newTestService(t, &fakeEngine{}, withTestSessions(sessions), func(deps *contract.Dependencies) {
		deps.LiveEvents = live
	})
	sessionID := viewSnapshot(t, componentsOf(service).Session.Snapshot).Session.ID
	projection := componentsOf(service).Conversation.TurnProjection

	err := service.RunHostTurn(
		context.Background(), sessionID, "host-live-fail", "run a tool",
		func(ctx context.Context, _, _ string, _ func(string)) (string, error) {
			projection.Start(ctx, "read_file", "call-live-fail", `{}`)
			projection.Complete(ctx, "read_file", "call-live-fail", `{}`, "ok", nil, time.Millisecond, nil)
			return "finished", nil
		},
	)
	if err == nil {
		t.Fatal("live publish failure did not fail the host turn")
	}
	if calls := sessions.snapshotCalls(); len(calls) != 0 {
		t.Fatalf("tool boundary persisted after lane failure: %+v", calls)
	}
	foundToolCompleted := false
	for _, kind := range live.calls {
		if kind == kernelevent.EventToolCompleted {
			foundToolCompleted = true
			break
		}
	}
	if !foundToolCompleted {
		t.Fatalf("live calls = %v", live.calls)
	}
}
