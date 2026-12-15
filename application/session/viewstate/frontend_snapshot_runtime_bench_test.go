package view_state

import (
	"strings"
	"testing"

	session "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/state"
)

func benchSnapshotApplication(b *testing.B) *SnapshotApplication {
	b.Helper()
	messages := make([]protocol.Message, 0, 200)
	body := strings.Repeat("tool output line\n", 200)
	for i := 0; i < 200; i++ {
		messages = append(messages, protocol.Message{ID: "m", Role: "assistant", Content: body})
	}
	units := session.NewDomain()
	b.Cleanup(units.Close)
	core := state.New(contract.Dependencies{})
	core.Snapshot = protocol.Snapshot{
		Revision:     9,
		Session:      protocol.SessionState{ID: "view"},
		Conversation: messages,
		Runtime:      protocol.RuntimeState{Model: "m", Provider: "p"},
	}
	return NewSnapshotApplication(NewCoordinator(Deps{Core: core, Units: units}), SnapshotDeps{
		Annotate: func(_ string, in []protocol.Message, _ bool) []protocol.Message { return in },
		Boards:   func(string) []protocol.BoardSnapshot { return nil },
	})
}

func BenchmarkSnapshotFullForRuntime(b *testing.B) {
	application := benchSnapshotApplication(b)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := application.Snapshot(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRuntimeViewForLivePublish(b *testing.B) {
	application := benchSnapshotApplication(b)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, _, err := application.RuntimeView(); err != nil {
			b.Fatal(err)
		}
	}
}
