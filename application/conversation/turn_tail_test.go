package conversation_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	applicationconversation "github.com/RedHuang-0622/seelex/application/conversation"
	"github.com/RedHuang-0622/seelex/kernel/session"
)

func TestConversationTurnTailCompletesWithoutPromotion(t *testing.T) {
	var calls []string
	tail := applicationconversation.NewTurnTail(applicationconversation.TurnTailDeps{
		RebindWorkspaceWhenIdle: func() { calls = append(calls, "rebind") },
		MarkPromotedConsumed: func(session_runtime.Location, string, string, []string) error {
			t.Fatal("无队列提升时不得标记 consumed")
			return nil
		},
		Publish: func(applicationconversation.Publication) { calls = append(calls, "publish") },
		StartNext: func(context.Context, string, string, applicationconversation.Request) {
			t.Fatal("无队列提升时不得启动下一轮")
		},
		ReconcileSessionRelease: func() { calls = append(calls, "release") },
		FlushToolRecord:         func(string) { calls = append(calls, "flush") },
	})

	tail.Complete(session_runtime.Location{}, applicationconversation.Publication{
		SessionID: "session-a",
		RequestID: "turn-a",
	}, nil)

	want := []string{"rebind", "publish", "release", "flush"}
	if strings.Join(calls, ",") != strings.Join(want, ",") {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

func TestConversationTurnTailSettlesAndStartsPromotedBatch(t *testing.T) {
	var calls []string
	tail := applicationconversation.NewTurnTail(applicationconversation.TurnTailDeps{
		RebindWorkspaceWhenIdle: func() { calls = append(calls, "rebind") },
		MarkPromotedConsumed: func(_ session_runtime.Location, sessionID, requestID string, _ []string) error {
			calls = append(calls, "mark:"+sessionID+":"+requestID)
			return errors.New("mark failed")
		},
		Publish: func(applicationconversation.Publication) { calls = append(calls, "publish") },
		StartNext: func(_ context.Context, sessionID, requestID string, _ applicationconversation.Request) {
			calls = append(calls, "start:"+sessionID+":"+requestID)
		},
		ReconcileSessionRelease: func() { calls = append(calls, "release") },
		FlushToolRecord:         func(string) { calls = append(calls, "flush") },
	})

	tail.Complete(session_runtime.Location{}, applicationconversation.Publication{
		SessionID: "session-a",
		RequestID: "turn-a",
		Promotion: applicationconversation.Promotion{
			Promoted:  true,
			RequestID: "turn-b",
		},
	}, context.Background())

	want := []string{
		"rebind",
		"mark:session-a:turn-b",
		"publish",
		"start:session-a:turn-b",
		"release",
		"flush",
	}
	if strings.Join(calls, ",") != strings.Join(want, ",") {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

// OnTurnBoundary（被动压缩异步化 v2 的回合收尾评估点）必须落在 Publish 之后、
// StartNext 之前：此刻本回合引擎调用已归零、提升轮尚未派发——是边界兑换
// （若 ready）与过线触发调度（若 idle）的干净窗口。提升轮场景最有判别力：
// boundary 夹在 publish 与 start 之间。
func TestConversationTurnTailOnTurnBoundaryRunsBetweenPublishAndStartNext(t *testing.T) {
	var calls []string
	tail := applicationconversation.NewTurnTail(applicationconversation.TurnTailDeps{
		RebindWorkspaceWhenIdle: func() { calls = append(calls, "rebind") },
		MarkPromotedConsumed: func(session_runtime.Location, string, string, []string) error {
			return nil
		},
		Publish: func(applicationconversation.Publication) { calls = append(calls, "publish") },
		StartNext: func(_ context.Context, sessionID, requestID string, _ applicationconversation.Request) {
			calls = append(calls, "start:"+sessionID+":"+requestID)
		},
		ReconcileSessionRelease: func() { calls = append(calls, "release") },
		FlushToolRecord:         func(string) { calls = append(calls, "flush") },
		OnTurnBoundary: func(sessionID string) {
			calls = append(calls, "boundary:"+sessionID)
		},
	})

	tail.Complete(session_runtime.Location{}, applicationconversation.Publication{
		SessionID: "session-a",
		RequestID: "turn-a",
		Promotion: applicationconversation.Promotion{
			Promoted:  true,
			RequestID: "turn-b",
		},
	}, context.Background())

	want := []string{
		"rebind",
		"publish",
		"boundary:session-a",
		"start:session-a:turn-b",
		"release",
		"flush",
	}
	if strings.Join(calls, ",") != strings.Join(want, ",") {
		t.Fatalf("calls = %v, want %v（boundary 必须在 publish 之后、提升轮派发之前）", calls, want)
	}
}
