package conversation

import (
	"fmt"
	"sync"
	"testing"

	"github.com/RedHuang-0622/seelex/application/event"
	sessionstate "github.com/RedHuang-0622/seelex/application/session/state"
	viewstate "github.com/RedHuang-0622/seelex/application/session/viewstate"
	"github.com/RedHuang-0622/seelex/contract"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	kernelstate "github.com/RedHuang-0622/seelex/kernel/state"
)

func newStreamBenchFixture(tb testing.TB, historyMessages int) (*StreamRuntime, *viewstate.Coordinator, string, string) {
	tb.Helper()
	core := kernelstate.New(contract.Dependencies{})
	units := sessionstate.NewDomain()
	tb.Cleanup(units.Close)
	sessionID := "bench-stream-session"
	requestID := "bench-stream-req"

	unit, err := sessionstate.NewSessionUnit(sessionID)
	if err != nil {
		tb.Fatal(err)
	}
	units.Register(unit)
	units.SetActive(sessionID)
	unit.SetChatState(protocol.ChatState{Running: true, RequestID: requestID}, unit.View)

	view := viewstate.NewCoordinator(viewstate.Deps{
		Core:             core,
		Units:            units,
		CurrentSessionID: func() string { return sessionID },
	})

	msgs := make([]protocol.Message, 0, historyMessages+1)
	for i := 0; i < historyMessages; i++ {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		msgs = append(msgs, protocol.Message{
			ID:      fmt.Sprintf("message-%d", i+1),
			Role:    role,
			Content: fmt.Sprintf("historical message content #%d with realistic length", i+1),
		})
	}
	msgs = append(msgs, protocol.Message{
		ID:      fmt.Sprintf("message-%d", historyMessages+1),
		Role:    "assistant",
		Content: "",
	})

	readFiles := make([]protocol.ReadFileRef, 20)
	for i := range readFiles {
		readFiles[i] = protocol.ReadFileRef{Path: fmt.Sprintf("pkg/module%d/file.go", i)}
	}

	core.ViewMu.Lock()
	core.Snapshot.Session.ID = sessionID
	core.Snapshot.Chat = protocol.ChatState{Running: true, RequestID: requestID}
	view.SessionViewMutateLocked(sessionID, func(v *sessionstate.View) {
		v.Conversation = msgs
		v.ReadFiles = readFiles
		v.TotalMessages = len(msgs)
	})
	view.MirrorActiveViewLocked()
	core.ViewMu.Unlock()

	rt := NewStreamRuntime(StreamRuntimeDeps{
		Core:                core,
		Units:               units,
		View:                view,
		SessionIDForRequest: func(string) string { return sessionID },
		PublishSessionEvent: func(kind event.EventKind, rev uint64, reqID, sid string, _ any) event.Event {
			return event.Event{Kind: kind, Revision: rev, RequestID: reqID, SessionID: sid}
		},
	})
	return rt, view, sessionID, requestID
}

// TestStreamVisibleDeltaConcurrentRace verifies zero data races between high-frequency
// AppendVisibleDelta writers and concurrent SnapshotView readers.
func TestStreamVisibleDeltaConcurrentRace(t *testing.T) {
	rt, view, _, requestID := newStreamBenchFixture(t, 200)
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					snap := view.SnapshotView()
					if len(snap.Conversation) != 201 {
						t.Errorf("unexpected conversation len=%d", len(snap.Conversation))
						return
					}
					content := snap.Conversation[len(snap.Conversation)-1].Content
					if len(content)%4 != 0 || (len(content) > 0 && content[:4] != "tok ") {
						t.Errorf("unexpected streamed content prefix/len: len=%d", len(content))
						return
					}
				}
			}
		}()
	}
	for i := 0; i < 200; i++ {
		rt.AppendVisibleDelta(requestID, "tok ")
	}
	close(stop)
	wg.Wait()

	snap := view.SnapshotView()
	if got := len(snap.Conversation[len(snap.Conversation)-1].Content); got != 200*4 {
		t.Fatalf("final assistant content len=%d, want %d", got, 200*4)
	}
}

// BenchmarkStreamVisibleDelta measures high-frequency streaming delta projection
// into the active session view and mirrored snapshot across realistic conversation sizes.
func BenchmarkStreamVisibleDelta(b *testing.B) {
	for _, historyLen := range []int{200, 1000} {
		b.Run(fmt.Sprintf("conv-%d-chunks-200", historyLen), func(b *testing.B) {
			rt, view, sessionID, requestID := newStreamBenchFixture(b, historyLen)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				rt.deps.Core.ViewMu.Lock()
				view.SessionViewMutateLocked(sessionID, func(v *sessionstate.View) {
					v.Conversation[len(v.Conversation)-1].Content = ""
				})
				view.MirrorActiveViewLocked()
				rt.deps.Core.ViewMu.Unlock()
				b.StartTimer()
				for c := 0; c < 200; c++ {
					rt.AppendVisibleDelta(requestID, "token-delta-")
				}
			}
		})
	}
}
