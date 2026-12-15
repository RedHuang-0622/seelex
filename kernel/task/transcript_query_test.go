package task_context

import (
	"reflect"
	"sync"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/state"
)

func transcriptQueryTestCoordinator(sessionID string, events []model.TranscriptEvent) *Coordinator {
	coordinator := NewCoordinator(Deps{
		Core:             &state.Core{},
		CurrentSessionID: func() string { return sessionID },
	})
	coordinator.stateMu.Lock()
	st := coordinator.sessionStateLocked(sessionID)
	st.transcript = append([]model.TranscriptEvent(nil), events...)
	st.transcriptSeq = 100
	coordinator.stateMu.Unlock()
	return coordinator
}

func TestTranscriptAfterSeqForMatchesTranscriptForFilter(t *testing.T) {
	// Seq 故意乱序出现，钉住"按 Seq 过滤且保持内部顺序"，与旧实现逐条一致。
	events := []model.TranscriptEvent{
		{Seq: 1, Role: "user", Content: "a"},
		{Seq: 5, Role: "assistant", Content: "b", ToolCalls: []model.TranscriptToolCall{{ID: "c1", Name: "read"}}},
		{Seq: 2, Role: "tool", Content: "c"},
		{Seq: 7, Role: "assistant", Content: "d", ToolCalls: []model.TranscriptToolCall{{ID: "c2"}, {ID: "c3"}}},
		{Seq: 9, Role: "user", Content: "e"},
	}
	coordinator := transcriptQueryTestCoordinator("s-after", events)
	for _, after := range []uint64{0, 1, 2, 5, 6, 9, 42} {
		want := make([]model.TranscriptEvent, 0)
		for _, event := range events {
			if event.Seq > after {
				want = append(want, event)
			}
		}
		got := coordinator.TranscriptAfterSeqFor("s-after", after)
		if len(want) == 0 {
			if len(got) != 0 {
				t.Fatalf("after=%d: got %d events, want 0", after, len(got))
			}
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("after=%d: got %#v, want %#v", after, got, want)
		}
	}
}

func TestTranscriptAfterSeqForReturnsDetachedCopies(t *testing.T) {
	events := []model.TranscriptEvent{{
		Seq:       2,
		Role:      "assistant",
		Content:   "original",
		ToolCalls: []model.TranscriptToolCall{{ID: "call-1", Name: "read", Arguments: "{}"}},
	}}
	coordinator := transcriptQueryTestCoordinator("s-detach", events)
	got := coordinator.TranscriptAfterSeqFor("s-detach", 1)
	if len(got) != 1 {
		t.Fatalf("got %d events, want 1", len(got))
	}
	got[0].Content = "mutated"
	got[0].ToolCalls[0].Arguments = `{"mutated":true}`
	got = append(got, model.TranscriptEvent{Seq: 99})

	fresh := coordinator.TranscriptAfterSeqFor("s-detach", 1)
	if len(fresh) != 1 || fresh[0].Content != "original" || fresh[0].ToolCalls[0].Arguments != "{}" {
		t.Fatalf("internal transcript was mutated through returned copy: %#v", fresh)
	}
}

func TestCloneTranscriptEventsToolCallsDoNotOverlap(t *testing.T) {
	events := []model.TranscriptEvent{
		{Seq: 1, Role: "assistant", ToolCalls: []model.TranscriptToolCall{{ID: "first"}}},
		{Seq: 2, Role: "assistant", ToolCalls: []model.TranscriptToolCall{{ID: "second"}}},
	}
	copied := cloneTranscriptEvents(events)
	copied[0].ToolCalls[0].ID = "mutated"
	copied[0].ToolCalls = append(copied[0].ToolCalls, model.TranscriptToolCall{ID: "extra"})
	if copied[1].ToolCalls[0].ID != "second" || len(copied[1].ToolCalls) != 1 {
		t.Fatalf("neighbor event ToolCalls corrupted: %#v", copied[1].ToolCalls)
	}
	if events[0].ToolCalls[0].ID != "first" {
		t.Fatalf("source event ToolCalls mutated: %#v", events[0].ToolCalls)
	}
}

func TestTranscriptReadOnlyQueriesTrackSameState(t *testing.T) {
	events := []model.TranscriptEvent{
		{Seq: 4, Role: "user", Content: "a"},
		{Seq: 8, Role: "assistant", Content: "b"},
	}
	coordinator := transcriptQueryTestCoordinator("s-len", events)
	if got := coordinator.TranscriptLenFor("s-len"); got != 2 {
		t.Fatalf("TranscriptLenFor = %d, want 2", got)
	}
	if got := coordinator.TranscriptLenFor("s-missing"); got != 0 {
		t.Fatalf("TranscriptLenFor(missing) = %d, want 0", got)
	}
	if seq, ok := coordinator.TranscriptSeqAtFor("s-len", 1); !ok || seq != 8 {
		t.Fatalf("TranscriptSeqAtFor(1) = (%d,%t), want (8,true)", seq, ok)
	}
	if seq, ok := coordinator.TranscriptSeqAtFor("s-len", 2); ok || seq != 0 {
		t.Fatalf("TranscriptSeqAtFor(2) = (%d,%t), want (0,false)", seq, ok)
	}
	if seq, ok := coordinator.TranscriptSeqAtFor("s-len", -1); ok || seq != 0 {
		t.Fatalf("TranscriptSeqAtFor(-1) = (%d,%t), want (0,false)", seq, ok)
	}
}

// TestTranscriptReadsAreConcurrentSafe 钉住读写隔离：写入方持续追加（含
// ToolCalls），快照读方拿到独立副本并可在锁外修改/追加自己的副本，-race 下
// 不得与内部 transcript 或其它读者共享可变底层数组。
func TestTranscriptReadsAreConcurrentSafe(t *testing.T) {
	const sessionID = "s-race"
	coordinator := NewCoordinator(Deps{
		Core:             &state.Core{},
		CurrentSessionID: func() string { return sessionID },
	})
	var wg sync.WaitGroup
	for writer := 0; writer < 2; writer++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				coordinator.AppendTranscriptEventForLocked(sessionID, model.TranscriptEvent{
					Role:      "assistant",
					Content:   "payload",
					ToolCalls: []model.TranscriptToolCall{{ID: "call", Name: "read"}},
				})
			}
		}()
	}
	for reader := 0; reader < 4; reader++ {
		wg.Add(1)
		go func(seed uint64) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				events := coordinator.TranscriptFor(sessionID)
				for index := range events {
					events[index].Content = "mutated"
					if len(events[index].ToolCalls) > 0 {
						events[index].ToolCalls[0].Arguments = "mutated"
					}
				}
				events = append(events, model.TranscriptEvent{Seq: seed + uint64(i)})
				for _, event := range coordinator.TranscriptAfterSeqFor(sessionID, seed) {
					if event.Content != "payload" && event.Content != "" {
						t.Errorf("unexpected content %q", event.Content)
						return
					}
					event.ToolCalls = append(event.ToolCalls, model.TranscriptToolCall{ID: "extra"})
				}
				length := coordinator.TranscriptLenFor(sessionID)
				if length > 0 {
					if _, ok := coordinator.TranscriptSeqAtFor(sessionID, length-1); !ok {
						t.Errorf("TranscriptSeqAtFor missed tail index %d", length-1)
						return
					}
				}
			}
		}(uint64(reader))
	}
	wg.Wait()
}
