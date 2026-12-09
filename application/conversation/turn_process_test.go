package conversation_test

import (
	"context"
	"testing"

	applicationconversation "github.com/RedHuang-0622/seelex/application/conversation"
	"github.com/RedHuang-0622/seelex/application/prompt"
	sessioncase "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/kernel/state"
	task_context "github.com/RedHuang-0622/seelex/kernel/task"
	"github.com/RedHuang-0622/seelex/middle/protocol/model"
)

type turnStateTestAdapter struct {
	*applicationconversation.TurnStateApplication
}

func (*turnStateTestAdapter) QueuedRequests(queued []sessioncase.QueuedRequest) []applicationconversation.Request {
	requests := make([]applicationconversation.Request, 0, len(queued))
	for _, item := range queued {
		requests = append(requests, applicationconversation.Request{DisplayInput: item.DisplayInput})
	}
	return requests
}

func (*turnStateTestAdapter) Combine(requests []applicationconversation.Request) applicationconversation.Request {
	if len(requests) == 0 {
		return applicationconversation.Request{}
	}
	return requests[0]
}

func TestConversationTurnProcessFinishesWhenQueueIsEmpty(t *testing.T) {
	idleCalls := 0
	process := applicationconversation.NewTurnProcess(applicationconversation.TurnProcessDeps{
		TurnState:      &turnStateTestAdapter{TurnStateApplication: applicationconversation.NewTurnState()},
		AnyChatRunning: func() bool { return false },
		MarkIdle:       func() { idleCalls++ },
	})
	unit := &queuePromotionTestUnit{
		chat:   model.ChatState{Running: true, RequestID: "turn-a"},
		cancel: func() {},
	}

	promotion := process.PromoteLocked("session-a", unit)

	if promotion.Promoted {
		t.Fatal("空队列不应提升下一回合")
	}
	if unit.chat.Running {
		t.Fatal("空队列时当前 ChatState 应结束 running")
	}
	if unit.cancel != nil {
		t.Fatal("空队列时当前 turn cancel 应清空")
	}
	if idleCalls != 1 {
		t.Fatalf("mark idle 调用次数 = %d, want 1", idleCalls)
	}
}

func TestConversationTurnProcessKeepsProcessBusyWhenOtherChatRuns(t *testing.T) {
	idleCalls := 0
	process := applicationconversation.NewTurnProcess(applicationconversation.TurnProcessDeps{
		TurnState:      &turnStateTestAdapter{TurnStateApplication: applicationconversation.NewTurnState()},
		AnyChatRunning: func() bool { return true },
		MarkIdle:       func() { idleCalls++ },
	})
	unit := &queuePromotionTestUnit{
		chat:   model.ChatState{Running: true, RequestID: "turn-a"},
		cancel: func() {},
	}

	process.PromoteLocked("session-a", unit)

	if idleCalls != 0 {
		t.Fatalf("其它会话仍运行时 mark idle 调用次数 = %d, want 0", idleCalls)
	}
}

// TestConversationTurnProcessHoldsQueueWhenPaused 钉住急停第一次停止的收尾语义：
// 队列 hold 时本轮结束只 Finish/Idle，pending 原样留着，**不**提升成下一轮。
func TestConversationTurnProcessHoldsQueueWhenPaused(t *testing.T) {
	idleCalls := 0
	process := applicationconversation.NewTurnProcess(applicationconversation.TurnProcessDeps{
		TurnState:      &turnStateTestAdapter{TurnStateApplication: applicationconversation.NewTurnState()},
		AnyChatRunning: func() bool { return false },
		MarkIdle:       func() { idleCalls++ },
	})
	pending := []sessioncase.QueuedRequest{{DisplayInput: "下一句"}}
	unit := &queuePromotionTestUnit{
		chat:      model.ChatState{Running: true, RequestID: "turn-a"},
		requests:  pending,
		cancel:    func() {},
		queueHeld: true,
	}

	promotion := process.PromoteLocked("session-a", unit)

	if promotion.Promoted {
		t.Fatal("队列被暂停时不得提升下一回合")
	}
	if got := len(unit.PendingRequests()); got != len(pending) {
		t.Fatalf("暂停时 pending = %d 条，want %d 条（队列原样保留）", got, len(pending))
	}
	if unit.chat.Running || unit.cancel != nil {
		t.Fatal("暂停收尾仍要结束本轮的 running/cancel")
	}
	if idleCalls != 1 {
		t.Fatalf("mark idle 调用次数 = %d, want 1", idleCalls)
	}
}

// TestConversationTurnProcessPromotesWhenNotHeld 是普通收尾的回归钉子：
// hold=false 时排队输入仍然整批提升成下一轮（既有行为逐字不变）。
func TestConversationTurnProcessPromotesWhenNotHeld(t *testing.T) {
	process := newPromotableTurnProcess()
	unit := &queuePromotionTestUnit{
		chat:     model.ChatState{Running: true, RequestID: "turn-a"},
		requests: []sessioncase.QueuedRequest{{DisplayInput: "下一句"}},
		cancel:   func() {},
	}

	promotion := process.PromoteLocked("session-a", unit)

	if !promotion.Promoted {
		t.Fatal("未暂停时排队输入必须提升成下一轮")
	}
	if got := len(unit.PendingRequests()); got != 0 {
		t.Fatalf("提升后 pending = %d 条，want 0", got)
	}
	if !unit.chat.Running || unit.chat.RequestID == "" {
		t.Fatal("提升后新一轮应处于 running 且带新的 request id")
	}
}

// TestConversationTurnProcessWritesDocumentsIntoUserRow 钉住文档附件与图片同一
// 写点：提交时随 Request 带进来的文档，必须落进这条 user 事件行；纯文本行保持
// nil（旧数据/旧调用方观感不变）。
func TestConversationTurnProcessWritesDocumentsIntoUserRow(t *testing.T) {
	process := newPromotableTurnProcess()
	unit := &queuePromotionTestUnit{cancel: func() {}}
	documents := []dto.ComposerDocument{
		{Ref: "doc:aa", Name: "合同.docx", MimeType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", Bytes: 12, Kind: "document"},
	}
	_, _, event := process.BeginWithRequestIDLocked(
		context.Background(), "session-a", unit,
		applicationconversation.Request{DisplayInput: "读这份文档", Documents: documents},
		applicationconversation.StartOptions{}, "turn-doc-1",
	)
	if len(event.Documents) != 1 || event.Documents[0].Ref != "doc:aa" {
		t.Fatalf("user 事件行 Documents = %+v, want doc:aa", event.Documents)
	}
	if event.Role != "user" {
		t.Fatalf("文档只能挂 user 行，实际 role = %q", event.Role)
	}

	plainUnit := &queuePromotionTestUnit{cancel: func() {}}
	_, _, plain := process.BeginWithRequestIDLocked(
		context.Background(), "session-a", plainUnit,
		applicationconversation.Request{DisplayInput: "纯文本"},
		applicationconversation.StartOptions{}, "turn-doc-2",
	)
	if plain.Documents != nil {
		t.Fatalf("纯文本 user 行 Documents 必须为 nil，实际 %#v", plain.Documents)
	}
}

// newPromotableTurnProcess 构造一个能真正执行 BeginLocked 的回合进程
// （真实 task 协调器 + 只做请求还原的 TurnState 桩）。
func newPromotableTurnProcess() *applicationconversation.TurnProcessApplication {
	nextID := 0
	return applicationconversation.NewTurnProcess(applicationconversation.TurnProcessDeps{
		Tasks: task_context.NewCoordinator(task_context.Deps{
			Core:             state.New(contract.Dependencies{}),
			CurrentSessionID: func() string { return "session-a" },
		}),
		TurnState:      &turnStateTestAdapter{TurnStateApplication: applicationconversation.NewTurnState()},
		NextRequestID:  func() string { nextID++; return "turn-next-" + string(rune('0'+nextID)) },
		EffortFor:      func(string) string { return "medium" },
		FallbackBudget: func(string) prompt.ReActBudget { return prompt.ReActBudget{MaxToolRounds: 3} },
		MarkBusy:       func() {},
		MarkIdle:       func() {},
		AnyChatRunning: func() bool { return false },
		SetSessionChat: func(string, model.ChatState) {},
	})
}
