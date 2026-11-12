package conversation_test

// turn_start_identity_test.go —— 回合起始发布的用户行必须携带回合身份（M2）。
//
// turn:<turn_id>:user 临时行由 raw turn.started 画出；权威 message.added(user)
// 的载荷只有带上同一个 turn_id，前端才能用**单一身份源**清掉临时行。四头猜测
// 集合（envelope/payload/chat.request_id 混拼）在跨轮交错时漏掉上一轮的临时行，
// 把同一句话画成两个气泡。载荷 turn_id 是唯一身份源，信封与载荷必须一致。

import (
	"context"
	"sync"
	"testing"

	applicationconversation "github.com/RedHuang-0622/seelex/application/conversation"
	sessioncase "github.com/RedHuang-0622/seelex/application/session/state"
	middleevent "github.com/RedHuang-0622/seelex/middle/protocol/event"
	"github.com/RedHuang-0622/seelex/middle/protocol/model"
)

func TestTurnStartPublishesUserRowWithTurnID(t *testing.T) {
	unit, err := sessioncase.NewSessionUnit("session-a")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.RWMutex
	queue := applicationconversation.NewQueue(applicationconversation.QueueDeps{
		TurnState: applicationconversation.NewTurnState(),
		Requests: applicationconversation.NewRequestApplication(applicationconversation.RequestDeps{
			ParseModelEnvelope: func(string) (string, int, bool) { return "", 0, false },
			WrapModelInput:     func(display, _ string) string { return display },
		}),
	})

	type published struct {
		kind      middleevent.EventKind
		requestID string
		payload   any
	}
	var publishedRows []published
	application := applicationconversation.NewTurnStart(applicationconversation.TurnStartDeps{
		ViewMu: &mu, Lifecycle: func() (bool, bool) { return false, false },
		SessionUnit:        func(string) *sessioncase.SessionUnit { return unit },
		IsActive:           func(string) bool { return true },
		IsRestoringLocked:  func(string) bool { return false },
		IsCompactingLocked: func(string) bool { return false },
		Queue:              queue, Process: &turnStartTestProcess{}, View: &turnStartTestView{},
		TitleFor:       func(input string) model.SessionTitle { return model.SessionTitle{Value: input} },
		SetSessionChat: func(string, model.ChatState) {}, PublishChatState: func(string) {},
		SetCurrentTaskBatch: func(string, string) {}, PublishRuntimeProjections: func() {},
		DiscardMailbox: func(string) {},
		PublishEvent: func(kind middleevent.EventKind, _ uint64, requestID, _ string, payload any) {
			publishedRows = append(publishedRows, published{kind: kind, requestID: requestID, payload: payload})
		},
		Dispatch: func(context.Context, string, string, applicationconversation.Request) {},
	})

	receipt, err := application.StartForAdmission(context.Background(), "session-a",
		applicationconversation.Request{DisplayInput: "看看这个仓库，是干啥的"}.WithClientMsgIDs("client-m2"))
	if err != nil {
		t.Fatal(err)
	}
	if receipt.TurnID != "turn-a" {
		t.Fatalf("受理回合号 = %q，want turn-a", receipt.TurnID)
	}

	addedRows := 0
	for _, row := range publishedRows {
		if row.kind != middleevent.EventMessageAdded {
			continue
		}
		message, ok := row.payload.(model.Message)
		if !ok {
			t.Fatalf("message.added 载荷类型 = %T，want model.Message", row.payload)
		}
		if message.TurnID != row.requestID {
			t.Fatalf("message.added(id=%s) 载荷 turn_id = %q，want 与信封一致 %q（单一身份源，前端据此清理 turn:*:user 临时行）",
				message.ID, message.TurnID, row.requestID)
		}
		addedRows++
	}
	if addedRows != 2 {
		t.Fatalf("应发布 message.added(user/assistant) 各一条，实际 %d 条（发布序列 = %+v）", addedRows, publishedRows)
	}
}
