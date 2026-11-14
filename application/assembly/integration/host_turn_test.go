package integration

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	kernelevent "github.com/RedHuang-0622/seelex/kernel/event"
)

func TestRunHostTurnReusesApplicationTurnAndCommit(t *testing.T) {
	sessions := &trackingSessions{}
	service := newTestService(t, &fakeEngine{}, withTestSessions(sessions))
	sessionID := viewSnapshot(t, componentsOf(service).Session.Snapshot).Session.ID

	err := service.RunHostTurn(
		context.Background(), sessionID, "host-turn-1", "hello host", nil, nil,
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

// TestRunHostTurnPersistsImagesOnUserRow pins the split delivery contract:
// turn.on attachments are resolved by sessiond and passed into the same
// Application request as the text. The resulting user row must carry the image
// metadata, otherwise the model may consume bytes while the transcript shows a
// text-only message.
func TestRunHostTurnPersistsImagesOnUserRow(t *testing.T) {
	service := newTestService(t, &fakeEngine{})
	sessionID := viewSnapshot(t, componentsOf(service).Session.Snapshot).Session.ID
	images := []dto.ComposerImage{{
		Ref: "media:host-image", Name: "shot.png", MimeType: "image/png", Bytes: 42,
	}}

	err := service.RunHostTurn(
		context.Background(), sessionID, "host-image-turn", "看看这张图", images, []string{"submit-image"},
		func(_ context.Context, gotSessionID, input string, onChunk func(string)) (string, error) {
			if gotSessionID != sessionID || input != "看看这张图" {
				t.Fatalf("stream got session=%q input=%q", gotSessionID, input)
			}
			onChunk("看到了")
			return "看到了", nil
		},
	)
	if err != nil {
		t.Fatalf("RunHostTurn: %v", err)
	}

	snapshot := viewSnapshot(t, componentsOf(service).Session.Snapshot)
	if len(snapshot.Conversation) < 2 {
		t.Fatalf("conversation = %+v", snapshot.Conversation)
	}
	row := snapshot.Conversation[0]
	if row.Role != "user" || len(row.Images) != 1 || row.Images[0].Ref != "media:host-image" {
		t.Fatalf("带图用户行 = %+v", row)
	}
}

// TestRunHostTurnCarriesClientMsgIDs —— WP-1 提交链身份的宿主入口判据：
// `RunHostTurn` 收到的 clientMsgIDs 必须原样落到用户行上（`client_msg_ids`），
// 两条同文提交 = 两个不同 id；不传（nil）则缺席、不空编静态值。
func TestRunHostTurnCarriesClientMsgIDs(t *testing.T) {
	sessions := &trackingSessions{}
	service := newTestService(t, &fakeEngine{}, withTestSessions(sessions))
	sessionID := viewSnapshot(t, componentsOf(service).Session.Snapshot).Session.ID
	stream := func(text string) func(context.Context, string, string, func(string)) (string, error) {
		return func(_ context.Context, gotSessionID, input string, onChunk func(string)) (string, error) {
			if gotSessionID != sessionID || input != text {
				t.Fatalf("stream got session=%q input=%q", gotSessionID, input)
			}
			onChunk("ok")
			return "ok", nil
		}
	}

	// 同文两条提交，身份各异：用户行必须逐字转发。
	ids := []string{"submit-host-a", "submit-host-b"}
	for want, id := range ids {
		err := service.RunHostTurn(
			context.Background(), sessionID, fmt.Sprintf("host-id-turn-%d", want+1),
			"一模一样的两句话", nil, []string{id}, stream("一模一样的两句话"),
		)
		if err != nil {
			t.Fatalf("第 %d 条 RunHostTurn: %v", want+1, err)
		}
	}

	snapshot := viewSnapshot(t, componentsOf(service).Session.Snapshot)
	// 两条提交各占一问一答；用户行在偶数位。
	for want, id := range ids {
		row := snapshot.Conversation[want*2]
		if row.Role != "user" || row.Content != "一模一样的两句话" {
			t.Fatalf("第 %d 条用户行 = %+v", want+1, row)
		}
		if len(row.ClientMsgIDs) != 1 || row.ClientMsgIDs[0] != id {
			t.Fatalf("第 %d 条用户行的提交身份 = %+v，want [%q]（宿主入口丢了/改写了 id）",
				want+1, row.ClientMsgIDs, id)
		}
	}

	// 缺席判据：不带 id 的宿主回合，用户行不空编。
	err := service.RunHostTurn(
		context.Background(), sessionID, "host-id-absent", "没有身份的一轮", nil, nil,
		stream("没有身份的一轮"),
	)
	if err != nil {
		t.Fatalf("缺席 RunHostTurn: %v", err)
	}
	snapshot = viewSnapshot(t, componentsOf(service).Session.Snapshot)
	row := snapshot.Conversation[4]
	if row.Role != "user" || row.Content != "没有身份的一轮" {
		t.Fatalf("缺席用户行 = %+v", row)
	}
	if len(row.ClientMsgIDs) != 0 {
		t.Fatalf("缺席回合的用户行凭空长出了提交身份：%+v", row.ClientMsgIDs)
	}
}

func TestRunHostTurnPersistsToolBoundaryBeforeNextIteration(t *testing.T) {
	sessions := &draftSnapshotSessions{}
	service := newTestService(t, &fakeEngine{}, withTestSessions(sessions))
	sessionID := viewSnapshot(t, componentsOf(service).Session.Snapshot).Session.ID
	projection := componentsOf(service).Conversation.TurnProjection

	err := service.RunHostTurn(
		context.Background(), sessionID, "host-tool-turn", "run a tool", nil, nil,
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
		context.Background(), sessionID, "host-live-fail", "run a tool", nil, nil,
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
