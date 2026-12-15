package view_state

import (
	"fmt"
	"testing"

	session "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/state"
)

func benchmarkConversationRows(dialogue, tools int) []protocol.Message {
	rows := make([]protocol.Message, 0, dialogue+tools+1)
	rows = append(rows, protocol.Message{ID: "sys", Role: "system", Content: "bootstrap"})
	for round := 0; round < dialogue; round++ {
		rows = append(rows,
			protocol.Message{ID: fmt.Sprintf("u-%d", round), Role: "user", Content: "question"},
			protocol.Message{ID: fmt.Sprintf("a-%d", round), Role: "assistant", Content: "answer"},
		)
	}
	for index := 0; index < tools; index++ {
		rows = append(rows, protocol.Message{
			ID:   fmt.Sprintf("tool-%d", index),
			Role: "tool_result",
			Tool: &protocol.ToolCall{ID: fmt.Sprintf("call-%d", index), Name: "bash"},
		})
	}
	return rows
}

func BenchmarkBoundConversationTail(b *testing.B) {
	rows := benchmarkConversationRows(80, 160)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = BoundConversationTail(rows, 40)
	}
}

func BenchmarkAppendMessageWindowed(b *testing.B) {
	rows := benchmarkConversationRows(40, 0)
	units := session.NewDomain()
	defer units.Close()
	unit, err := session.NewSessionUnit("bench-window")
	if err != nil {
		b.Fatal(err)
	}
	units.Register(unit)
	core := state.New(contract.Dependencies{})
	core.Snapshot.Session.ID = "bench-window"
	coordinator := NewCoordinator(Deps{
		Core:   core,
		Units:  units,
		Tasks:  sessionRuntimeTasks{},
		Limits: func() dto.ViewLimits { return dto.ViewLimits{HistoryWindow: 40} },
	})
	coordinator.Snapshot.Conversation = append([]protocol.Message(nil), rows...)
	unit.View.Conversation = append([]protocol.Message(nil), rows...)
	unit.View.TotalMessages = 40
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		coordinator.ViewMu.Lock()
		coordinator.AppendMessageLockedFor("bench-window", "assistant", "stream chunk", nil)
		coordinator.ViewMu.Unlock()
	}
}

var _ = state.New
