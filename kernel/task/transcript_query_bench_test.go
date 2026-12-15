package task_context

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/state"
)

func benchmarkTranscriptCoordinator(n int) (*Coordinator, string) {
	const sessionID = "bench-session"
	coordinator := NewCoordinator(Deps{
		Core:             &state.Core{},
		CurrentSessionID: func() string { return sessionID },
	})
	coordinator.stateMu.Lock()
	defer coordinator.stateMu.Unlock()
	st := coordinator.sessionStateLocked(sessionID)
	st.transcript = make([]model.TranscriptEvent, 0, n)
	for index := 0; index < n; index++ {
		event := model.TranscriptEvent{
			Seq:     uint64(index + 1),
			Role:    "assistant",
			Content: "assistant response payload for allocation benchmark",
		}
		if index%4 == 0 {
			event.ToolCalls = []model.TranscriptToolCall{{
				ID:        "call-id",
				Name:      "read_file",
				Arguments: `{"path":"README.md"}`,
			}}
		}
		st.transcript = append(st.transcript, event)
	}
	st.transcriptSeq = uint64(n)
	return coordinator, sessionID
}

func BenchmarkTranscriptFor(b *testing.B) {
	coordinator, sessionID := benchmarkTranscriptCoordinator(500)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = coordinator.TranscriptFor(sessionID)
	}
}

func BenchmarkTranscriptAfterSeqFor(b *testing.B) {
	coordinator, sessionID := benchmarkTranscriptCoordinator(500)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = coordinator.TranscriptAfterSeqFor(sessionID, 495)
	}
}

func BenchmarkTranscriptLenFor(b *testing.B) {
	coordinator, sessionID := benchmarkTranscriptCoordinator(500)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = coordinator.TranscriptLenFor(sessionID)
	}
}
