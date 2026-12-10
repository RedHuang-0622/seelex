package conversation_test

import (
	"sync"
	"testing"

	applicationconversation "github.com/RedHuang-0622/seelex/application/conversation"
	sessioncase "github.com/RedHuang-0622/seelex/application/session/state"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

func newEditableQueue(t *testing.T, unit *sessioncase.SessionUnit, recalled *[]string, reordered *[]string) *applicationconversation.QueueApplication {
	t.Helper()
	var viewMu sync.RWMutex
	return applicationconversation.NewQueue(applicationconversation.QueueDeps{
		ViewMu:    &viewMu,
		Lifecycle: func() (bool, bool) { return false, false },
		ResolveUnit: func(string) (string, applicationconversation.QueueUnit, error) {
			return "session-a", unit, nil
		},
		IsActive:        func(string) bool { return true },
		MirrorChatState: func(string, model.ChatState) {},
		BumpRevision:    func() uint64 { return 1 },
		PublishSnapshot: func(uint64, string) {},
		PublishChatState: func(string) {
		},
		TurnState: applicationconversation.NewTurnState(),
		DurableRecall: func(_ string, ids []string) error {
			*recalled = append([]string(nil), ids...)
			return nil
		},
		DurableReorder: func(_ string, ids []string) error {
			*reordered = append([]string(nil), ids...)
			return nil
		},
	})
}

func TestRecallQueuedInputMirrorsDurableRemoval(t *testing.T) {
	unit, err := sessioncase.NewSessionUnit("session-a")
	if err != nil {
		t.Fatal(err)
	}
	unit.Enqueue(sessioncase.QueuedRequest{DisplayInput: "keep", ClientMsgIDs: []string{"keep"}})
	unit.Enqueue(sessioncase.QueuedRequest{DisplayInput: "drop", ClientMsgIDs: []string{"drop"}})
	var recalled, reordered []string
	queue := newEditableQueue(t, unit, &recalled, &reordered)

	text, err := queue.RecallQueuedInput("session-a", 1)
	if err != nil || text != "drop" {
		t.Fatalf("recall = %q err=%v", text, err)
	}
	if len(recalled) != 1 || recalled[0] != "drop" {
		t.Fatalf("durable recall ids = %v, want [drop]", recalled)
	}
}

func TestReorderQueuedInputMirrorsDurableOrder(t *testing.T) {
	unit, err := sessioncase.NewSessionUnit("session-a")
	if err != nil {
		t.Fatal(err)
	}
	unit.Enqueue(sessioncase.QueuedRequest{DisplayInput: "A", ClientMsgIDs: []string{"a"}})
	unit.Enqueue(sessioncase.QueuedRequest{DisplayInput: "B", ClientMsgIDs: []string{"b"}})
	var recalled, reordered []string
	queue := newEditableQueue(t, unit, &recalled, &reordered)

	if err := queue.ReorderQueuedInput("session-a", 0, 1); err != nil {
		t.Fatal(err)
	}
	if len(reordered) != 2 || reordered[0] != "b" || reordered[1] != "a" {
		t.Fatalf("durable reorder ids = %v, want [b a]", reordered)
	}
}
