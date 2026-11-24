package gui

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
	sessionruntime "github.com/RedHuang-0622/seelex/kernel/session"
)

// reproSessionRows mirrors boot/sessiondapp/application.go:sessionContentOf —
// each persisted TranscriptEvent is flattened to a single ConversationRow/port.Row
// carrying only Seq, ID, Role, Content, and At (no ToolCalls / ToolCallID / Name).
func reproSessionRows(events []protocol.TranscriptEvent) []port.Row {
	rows := make([]port.Row, 0, len(events))
	for _, ev := range events {
		rows = append(rows, port.Row{
			Seq:     ev.Seq,
			ID:      ev.MessageID,
			Role:    ev.Role,
			Content: ev.Content,
			At:      ev.CreatedAt,
		})
	}
	return rows
}

func mustMarshalView(t *testing.T, conversation []protocol.Message) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(protocol.Snapshot{
		ProtocolVersion: protocol.ProtocolVersion,
		Conversation:    conversation,
	})
	if err != nil {
		t.Fatalf("marshal snapshot view: %v", err)
	}
	return raw
}

func findToolInputByID(messages []protocol.Message, callID string) (args string, hasStart bool, result string, hasResult bool) {
	for _, msg := range messages {
		if msg.Tool == nil || msg.Tool.ID != callID {
			continue
		}
		if msg.Role == "tool_result" {
			hasResult = true
			result = msg.Tool.Result
		} else {
			hasStart = true
			args = msg.Tool.Arguments
		}
	}
	return args, hasStart, result, hasResult
}

// TestReproToolInputLoss_ColdResumeWithReasoningOrNarration reproduces tool input
// loss on session restore / history load when an assistant tool_call event also
// carries reasoning_content or narration content (93.8% of tool_call events in
// real session-0a140ca58bce2b4d).
func TestReproToolInputLoss_ColdResumeWithReasoningOrNarration(t *testing.T) {
	at := time.Date(2026, 11, 24, 3, 56, 0, 0, time.UTC)
	const wantArgs = `{"path":"docs/design.md"}`
	const wantOutput = "# Design Doc\nhello world"

	events := []protocol.TranscriptEvent{
		{
			Seq: 1, MessageID: "message-1", Kind: protocol.TranscriptEventKindUserInput,
			Role: "user", Content: "读一下 docs/design.md", CreatedAt: at,
		},
		{
			Seq: 2, MessageID: "message-2", Kind: protocol.TranscriptEventKindToolCall,
			Role: "assistant", ReasoningContent: "先读取设计文档确认细节。", Content: "我先读一下文档。",
			ToolCalls: []protocol.TranscriptToolCall{
				{ID: "call-read-1", Name: "read_file", Arguments: wantArgs},
			},
			CreatedAt: at.Add(time.Second),
		},
		{
			Seq: 3, MessageID: "message-3", Kind: protocol.TranscriptEventKindToolOutput,
			Role: "tool", ToolCallID: "call-read-1", Name: "read_file",
			Content: wantOutput, CreatedAt: at.Add(2 * time.Second),
		},
	}

	rich := sessionruntime.ProjectConversationEvents(events, sessionruntime.ConversationProjectionPolicy{})
	projected := projectDriverSnapshot(port.Snapshot{
		SessionID: "sess-repro-cold",
		Rows:      reproSessionRows(events),
		View:      mustMarshalView(t, rich),
	}, nil)

	args, hasStart, result, hasResult := findToolInputByID(projected.Conversation, "call-read-1")
	if !hasResult || result != wantOutput {
		t.Fatalf("expected tool_result output to survive, got hasResult=%v result=%q", hasResult, result)
	}
	if !hasStart || args != wantArgs {
		t.Fatalf("REPRODUCED: tool input lost on cold resume! hasStart=%v args=%q (want %q), while output survived=%q; projected=%+v",
			hasStart, args, wantArgs, result, projected.Conversation)
	}
}

// TestReproToolInputLoss_ParallelToolCallsDropEarlierInputs reproduces tool input
// loss when one assistant event declares >=2 parallel tool_calls (62.5% of
// tool_call events in real session-0a140ca58bce2b4d).
func TestReproToolInputLoss_ParallelToolCallsDropEarlierInputs(t *testing.T) {
	at := time.Date(2026, 11, 24, 3, 56, 0, 0, time.UTC)
	events := []protocol.TranscriptEvent{
		{
			Seq: 10, MessageID: "", Kind: protocol.TranscriptEventKindToolCall,
			Role: "assistant",
			ToolCalls: []protocol.TranscriptToolCall{
				{ID: "call-1", Name: "read_file", Arguments: `{"path":"docs/a.md"}`},
				{ID: "call-2", Name: "read_file", Arguments: `{"path":"docs/b.md"}`},
			},
			CreatedAt: at,
		},
		{
			Seq: 11, MessageID: "message-11", Kind: protocol.TranscriptEventKindToolOutput,
			Role: "tool", ToolCallID: "call-1", Name: "read_file",
			Content: "body-A", CreatedAt: at.Add(time.Second),
		},
		{
			Seq: 12, MessageID: "message-12", Kind: protocol.TranscriptEventKindToolOutput,
			Role: "tool", ToolCallID: "call-2", Name: "read_file",
			Content: "body-B", CreatedAt: at.Add(2 * time.Second),
		},
	}

	rich := sessionruntime.ProjectConversationEvents(events, sessionruntime.ConversationProjectionPolicy{})
	projected := projectDriverSnapshot(port.Snapshot{
		SessionID: "sess-repro-parallel",
		Rows:      reproSessionRows(events),
		View:      mustMarshalView(t, rich),
	}, nil)

	args1, hasStart1, res1, hasRes1 := findToolInputByID(projected.Conversation, "call-1")
	if !hasRes1 || res1 != "body-A" {
		t.Fatalf("expected call-1 output to survive, got hasRes1=%v res1=%q", hasRes1, res1)
	}
	if !hasStart1 || args1 != `{"path":"docs/a.md"}` {
		t.Fatalf("REPRODUCED: parallel call-1 input lost! hasStart=%v args=%q, while output survived=%q; projected=%+v",
			hasStart1, args1, res1, projected.Conversation)
	}
}

// TestReproToolInputLoss_TurnEndLiveAppendWithoutSeqOrMessageID reproduces tool
// input loss at turn end when live view rows have EventSeq=0 and the persisted
// tool_call row has empty message_id (43.8% of tool_call events in real
// session-0a140ca58bce2b4d).
func TestReproToolInputLoss_TurnEndLiveAppendWithoutSeqOrMessageID(t *testing.T) {
	at := time.Date(2026, 11, 24, 3, 56, 0, 0, time.UTC)
	const wantArgs = `{"path":"docs/spec.md"}`
	const wantOutput = "spec content"

	pageRows := []port.Row{
		{Seq: 20, ID: "", Role: "assistant", Content: "", At: at},
		{Seq: 21, ID: "message-21", Role: "tool", Content: wantOutput, At: at.Add(time.Second)},
	}
	liveRichRows := []protocol.Message{
		{
			ID: "message-20-0", Role: "tool", EventSeq: 0,
			Tool: &protocol.ToolCall{
				ID: "call-live-1", Name: "read_file", Arguments: wantArgs,
				Status: dto.ToolEventSuccess,
			},
		},
		{
			ID: "message-21", Role: "tool_result", EventSeq: 0, Content: wantOutput,
			Tool: &protocol.ToolCall{
				ID: "call-live-1", Name: "read_file", Result: wantOutput,
				Status: dto.ToolEventSuccess,
			},
		},
	}

	projected := projectDriverSnapshot(port.Snapshot{
		SessionID: "sess-repro-live-end",
		Rows:      pageRows,
		View:      mustMarshalView(t, liveRichRows),
	}, nil)

	args, hasStart, result, hasResult := findToolInputByID(projected.Conversation, "call-live-1")
	if !hasResult || result != wantOutput {
		t.Fatalf("expected live tool_result output to survive, got hasResult=%v result=%q", hasResult, result)
	}
	if !hasStart || args != wantArgs {
		t.Fatalf("REPRODUCED: live turn-end tool input lost! hasStart=%v args=%q (want %q), while output survived=%q; projected=%+v",
			hasStart, args, wantArgs, result, projected.Conversation)
	}
}

// TestToolInputPreserved_HistoryPageWithoutView verifies that structured
// port.Row payloads (from session.history / dormant sessions without View)
// preserve all tool inputs, reasoning, narration, and outputs via the single
// authoritative ProjectConversationEvents projection.
func TestToolInputPreserved_HistoryPageWithoutView(t *testing.T) {
	at := time.Date(2026, 11, 24, 3, 56, 0, 0, time.UTC)
	rows := []port.Row{
		{
			Seq: 1, ID: "message-1", Kind: protocol.TranscriptEventKindUserInput,
			Role: "user", Content: "请读两个文档", At: at,
		},
		{
			Seq: 2, ID: "", Kind: protocol.TranscriptEventKindToolCall,
			Role: "assistant", Content: "我并行读取两个文档。", ReasoningContent: "先读设计稿和规范。",
			ToolCalls: []port.RowToolCall{
				{ID: "call-doc-1", Name: "read_file", Arguments: `{"path":"docs/a.md"}`},
				{ID: "call-doc-2", Name: "read_file", Arguments: `{"path":"docs/b.md"}`},
			},
			At: at.Add(time.Second),
		},
		{
			Seq: 3, ID: "message-3", Kind: protocol.TranscriptEventKindToolOutput,
			Role: "tool", ToolCallID: "call-doc-1", ToolName: "read_file",
			Content: "content-A", At: at.Add(2 * time.Second),
		},
		{
			Seq: 4, ID: "message-4", Kind: protocol.TranscriptEventKindToolOutput,
			Role: "tool", ToolCallID: "call-doc-2", ToolName: "read_file",
			Content: "content-B", At: at.Add(3 * time.Second),
		},
	}

	// No snapshot.View (identical to session.history older pages or dormant sessions).
	projected := projectDriverSnapshot(port.Snapshot{
		SessionID: "sess-history-no-view",
		Rows:      rows,
	}, nil)

	for _, tc := range []struct {
		callID, wantArgs, wantOut string
	}{
		{"call-doc-1", `{"path":"docs/a.md"}`, "content-A"},
		{"call-doc-2", `{"path":"docs/b.md"}`, "content-B"},
	} {
		args, hasStart, out, hasResult := findToolInputByID(projected.Conversation, tc.callID)
		if !hasStart || args != tc.wantArgs {
			t.Fatalf("%s input missing without View: hasStart=%v args=%q want=%q", tc.callID, hasStart, args, tc.wantArgs)
		}
		if !hasResult || out != tc.wantOut {
			t.Fatalf("%s output missing without View: hasResult=%v out=%q want=%q", tc.callID, hasResult, out, tc.wantOut)
		}
	}
}

// TestToolInputPreserved_StructuredRowsEnrichedByLiveView verifies that when
// both structured port.Row and sessiond View are present, durable tool inputs
// stay intact while runtime metadata (Duration, ResultRef, Truncated) is merged.
func TestToolInputPreserved_StructuredRowsEnrichedByLiveView(t *testing.T) {
	at := time.Date(2026, 11, 24, 3, 56, 0, 0, time.UTC)
	const wantArgs = `{"path":"docs/large.md"}`
	rows := []port.Row{
		{
			Seq: 10, ID: "message-10", Kind: protocol.TranscriptEventKindToolCall,
			Role: "assistant", ReasoningContent: "读取大文档",
			ToolCalls: []port.RowToolCall{
				{ID: "call-big-1", Name: "read_file", Arguments: wantArgs},
			},
			At: at,
		},
		{
			Seq: 11, ID: "message-11", Kind: protocol.TranscriptEventKindToolOutput,
			Role: "tool", ToolCallID: "call-big-1", ToolName: "read_file",
			Content: "preview...", At: at.Add(time.Second),
		},
	}
	liveView := []protocol.Message{
		{
			ID: "live-tool-1", Role: "tool", EventSeq: 0,
			Tool: &protocol.ToolCall{
				ID: "call-big-1", Name: "read_file", Arguments: wantArgs,
				Status: dto.ToolEventSuccess,
			},
		},
		{
			ID: "live-res-1", Role: "tool_result", EventSeq: 0, Content: "preview...",
			Tool: &protocol.ToolCall{
				ID: "call-big-1", Name: "read_file", Result: "preview...",
				Status: dto.ToolEventSuccess, Duration: 42 * time.Millisecond,
				ResultRef: "tr-abc", Truncated: true, TotalChars: 99999,
			},
		},
	}

	projected := projectDriverSnapshot(port.Snapshot{
		SessionID: "sess-structured-enriched",
		Rows:      rows,
		View:      mustMarshalView(t, liveView),
	}, nil)

	args, hasStart, out, hasResult := findToolInputByID(projected.Conversation, "call-big-1")
	if !hasStart || args != wantArgs || !hasResult || out != "preview..." {
		t.Fatalf("structured+live merge lost tool IO: hasStart=%v args=%q hasResult=%v out=%q", hasStart, args, hasResult, out)
	}
	var enrichedResult *protocol.ToolCall
	for _, msg := range projected.Conversation {
		if msg.Role == "tool_result" && msg.Tool != nil && msg.Tool.ID == "call-big-1" {
			enrichedResult = msg.Tool
		}
	}
	if enrichedResult == nil || enrichedResult.ResultRef != "tr-abc" || !enrichedResult.Truncated || enrichedResult.Duration != 42*time.Millisecond {
		t.Fatalf("runtime metadata lost during structured+live merge: %+v", enrichedResult)
	}
}

// TestToolInputPreserved_ParallelLiveAppendWithoutMessageID verifies that even
// with legacy flat rows (no ToolCalls on port.Row) and live EventSeq=0, parallel
// calls all keep their tool input accessible to the frontend.
func TestToolInputPreserved_ParallelLiveAppendWithoutMessageID(t *testing.T) {
	at := time.Date(2026, 11, 24, 3, 56, 0, 0, time.UTC)
	pageRows := []port.Row{
		{Seq: 30, ID: "", Role: "assistant", Content: "", At: at},
		{Seq: 31, ID: "message-31", Role: "tool", Content: "out-1", At: at.Add(time.Second)},
		{Seq: 32, ID: "message-32", Role: "tool", Content: "out-2", At: at.Add(2 * time.Second)},
	}
	liveRich := []protocol.Message{
		{ID: "m-30-0", Role: "tool", Tool: &protocol.ToolCall{ID: "c1", Name: "read_file", Arguments: `{"path":"a.md"}`, Status: dto.ToolEventSuccess}},
		{ID: "m-30-1", Role: "tool", Tool: &protocol.ToolCall{ID: "c2", Name: "read_file", Arguments: `{"path":"b.md"}`, Status: dto.ToolEventSuccess}},
		{ID: "m-31", Role: "tool_result", Content: "out-1", Tool: &protocol.ToolCall{ID: "c1", Name: "read_file", Result: "out-1", Status: dto.ToolEventSuccess}},
		{ID: "m-32", Role: "tool_result", Content: "out-2", Tool: &protocol.ToolCall{ID: "c2", Name: "read_file", Result: "out-2", Status: dto.ToolEventSuccess}},
	}
	projected := projectDriverSnapshot(port.Snapshot{
		SessionID: "sess-parallel-live",
		Rows:      pageRows,
		View:      mustMarshalView(t, liveRich),
	}, nil)

	// Verify both calls carry their Arguments (either on role=tool or backfilled on tool_result).
	gotArgs := map[string]string{}
	for _, msg := range projected.Conversation {
		if msg.Tool != nil && msg.Tool.ID != "" && msg.Tool.Arguments != "" {
			gotArgs[msg.Tool.ID] = msg.Tool.Arguments
		}
	}
	if gotArgs["c1"] != `{"path":"a.md"}` || gotArgs["c2"] != `{"path":"b.md"}` {
		t.Fatalf("parallel live append lost tool arguments: got=%+v projected=%+v", gotArgs, projected.Conversation)
	}
}
