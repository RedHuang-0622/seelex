package session_test

import (
	"sync"
	"testing"

	"github.com/RedHuang-0622/seelex/application/event"
	applicationsession "github.com/RedHuang-0622/seelex/application/session"
	"github.com/RedHuang-0622/seelex/contract/protocol"
)

type interactionObserverLock struct {
	mu sync.Mutex
}

func (lock *interactionObserverLock) Lock()   { lock.mu.Lock() }
func (lock *interactionObserverLock) Unlock() { lock.mu.Unlock() }

type interactionObserverUnit struct {
	added   []string
	removed []string
}

func (unit *interactionObserverUnit) AddApproval(id string) { unit.added = append(unit.added, id) }
func (unit *interactionObserverUnit) RemoveApproval(id string) {
	unit.removed = append(unit.removed, id)
}

func TestInteractionObserverKeepsBackgroundApprovalOutOfViewSlot(t *testing.T) {
	lock := &interactionObserverLock{}
	view := &model.Snapshot{Session: model.SessionState{ID: "session-a"}}
	units := map[string]*interactionObserverUnit{
		"session-a": {},
		"session-b": {},
	}
	pending := map[string][]model.Interaction{}
	var calls []string
	application := applicationsession.NewInteractionObserver(applicationsession.InteractionObserverDeps{
		Lock:          lock,
		Snapshot:      view,
		ViewSessionID: func() string { return view.Session.ID },
		Unit: func(sessionID string) applicationsession.ApprovalUnit {
			return units[sessionID]
		},
		PendingBySession: func(sessionID string) []model.Interaction {
			return append([]model.Interaction(nil), pending[sessionID]...)
		},
		BumpRevision: func() uint64 { return 7 },
		PublishEvent: func(kind event.EventKind, _ uint64, _ string, sessionID string, _ any) {
			calls = append(calls, string(kind)+":"+sessionID)
		},
		PublishSessionStateChanged: func(sessionID string) {
			calls = append(calls, "state:"+sessionID)
		},
	})

	application.Observe("session-b", "ask-b", &model.Interaction{
		ID: "ask-b", Options: []model.InteractionOption{{ID: "allow"}},
	})

	if view.Interaction != nil {
		t.Fatalf("background approval entered view slot: %+v", view.Interaction)
	}
	if len(units["session-b"].added) != 1 {
		t.Fatalf("background unit approvals = %v", units["session-b"].added)
	}
	if got := joinObserverCalls(calls); got != "interaction.opened:session-b,state:session-b" {
		t.Fatalf("calls = %s", got)
	}

	pending["session-a"] = []model.Interaction{{ID: "ask-a", SessionID: "session-a"}}
	application.MirrorLocked("session-a")
	if view.Interaction == nil || view.Interaction.ID != "ask-a" {
		t.Fatalf("view approval mirror = %+v", view.Interaction)
	}
}

// TestInteractionObserverMirrorsNextPendingAndPublishesOpened：同一会话多笔待批
// 时，当前卡结案后镜像出来的下一张卡必须也发出 interaction.opened——只改单格
// 不发事件，事件驱动的显示面（TUI/前端订阅）就永远看不到它，而它仍在阻塞回合
// （"隐藏但仍阻塞"）。
func TestInteractionObserverMirrorsNextPendingAndPublishesOpened(t *testing.T) {
	lock := &interactionObserverLock{}
	view := &model.Snapshot{Session: model.SessionState{ID: "session-a"}}
	pending := map[string][]model.Interaction{
		"session-a": {{ID: "ask-1", SessionID: "session-a"}, {ID: "ask-2", SessionID: "session-a"}},
	}
	type publishedEvent struct {
		kind      string
		requestID string
		payload   any
	}
	var events []publishedEvent
	application := applicationsession.NewInteractionObserver(applicationsession.InteractionObserverDeps{
		Lock:          lock,
		Snapshot:      view,
		ViewSessionID: func() string { return view.Session.ID },
		Unit:          func(string) applicationsession.ApprovalUnit { return nil },
		PendingBySession: func(sessionID string) []model.Interaction {
			return append([]model.Interaction(nil), pending[sessionID]...)
		},
		BumpRevision: func() uint64 { return 9 },
		PublishEvent: func(kind event.EventKind, _ uint64, requestID, _ string, payload any) {
			events = append(events, publishedEvent{kind: string(kind), requestID: requestID, payload: payload})
		},
		PublishSessionStateChanged: func(string) {},
	})
	application.Observe("session-a", "ask-1", &model.Interaction{
		ID: "ask-1", SessionID: "session-a",
		Options: []model.InteractionOption{{ID: "allow"}},
	})
	if view.Interaction == nil || view.Interaction.ID != "ask-1" {
		t.Fatalf("首张待批未进视图单格：%+v", view.Interaction)
	}

	// 模拟第一张卡结案：broker 先从待批集合摘除，再通知观察面。
	pending["session-a"] = []model.Interaction{{ID: "ask-2", SessionID: "session-a"}}
	application.Observe("session-a", "ask-1", nil)
	if view.Interaction == nil || view.Interaction.ID != "ask-2" {
		t.Fatalf("首张结案后单格应镜像下一张待批：%+v", view.Interaction)
	}
	var openedNext bool
	for _, published := range events {
		if published.kind != "interaction.opened" || published.requestID != "ask-2" {
			continue
		}
		if interaction, ok := published.payload.(*model.Interaction); ok && interaction != nil && interaction.ID == "ask-2" {
			openedNext = true
		}
	}
	if !openedNext {
		t.Fatalf("镜像出来的下一张卡没有 interaction.opened 事件（事件驱动显示面看不到它，回合仍被阻塞）：%+v", events)
	}
}

// TestInteractionObserverHiddenCloseKeepsVisibleCard：隐藏的第二张卡结案时，
// 视图单格里的第一张卡不得被清掉（否则可见卡凭空消失、仍在阻塞）。
func TestInteractionObserverHiddenCloseKeepsVisibleCard(t *testing.T) {
	lock := &interactionObserverLock{}
	view := &model.Snapshot{Session: model.SessionState{ID: "session-a"}}
	pending := map[string][]model.Interaction{
		"session-a": {{ID: "ask-1", SessionID: "session-a"}, {ID: "ask-2", SessionID: "session-a"}},
	}
	application := applicationsession.NewInteractionObserver(applicationsession.InteractionObserverDeps{
		Lock:          lock,
		Snapshot:      view,
		ViewSessionID: func() string { return view.Session.ID },
		Unit:          func(string) applicationsession.ApprovalUnit { return nil },
		PendingBySession: func(sessionID string) []model.Interaction {
			return append([]model.Interaction(nil), pending[sessionID]...)
		},
		BumpRevision:               func() uint64 { return 9 },
		PublishEvent:               func(event.EventKind, uint64, string, string, any) {},
		PublishSessionStateChanged: func(string) {},
	})
	application.Observe("session-a", "ask-1", &model.Interaction{ID: "ask-1", SessionID: "session-a"})
	application.Observe("session-a", "ask-2", &model.Interaction{ID: "ask-2", SessionID: "session-a"})
	// 让单格回到队列头（切回会话时的镜像口径），此时 ask-2 是隐藏卡。
	application.MirrorLocked("session-a")
	if view.Interaction == nil || view.Interaction.ID != "ask-1" {
		t.Fatalf("MirrorLocked 应投队列头 ask-1：%+v", view.Interaction)
	}
	pending["session-a"] = []model.Interaction{{ID: "ask-1", SessionID: "session-a"}}
	application.Observe("session-a", "ask-2", nil)
	if view.Interaction == nil || view.Interaction.ID != "ask-1" {
		t.Fatalf("隐藏卡结案清掉了可见卡：%+v", view.Interaction)
	}
}

func joinObserverCalls(calls []string) string {
	out := ""
	for index, call := range calls {
		if index > 0 {
			out += ","
		}
		out += call
	}
	return out
}
