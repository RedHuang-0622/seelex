package gui

import (
	"testing"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

func TestReproReloadMissingMessage9(t *testing.T) {
	rows := []port.Row{
		{Seq: 1, ID: "", Kind: "internal", Role: "system", Content: "toolset"},
		{Seq: 2, ID: "message-2", Kind: "user_input", Role: "user", Content: "read and edit"},
		{Seq: 3, ID: "message-3-0", Kind: "tool_call", Role: "assistant", Content: "checking", ToolCalls: []port.RowToolCall{{ID: "c1", Name: "read_file", Arguments: "{}"}}},
		{Seq: 4, ID: "message-4", Kind: "tool_output", Role: "tool", Content: "before", ToolCallID: "c1", ToolName: "read_file"},
		{Seq: 5, ID: "message-5-0", Kind: "tool_call", Role: "assistant", Content: "editing", ToolCalls: []port.RowToolCall{{ID: "c2", Name: "edit_file", Arguments: "{}"}}},
		{Seq: 6, ID: "message-6", Kind: "tool_output", Role: "tool", Content: "ok", ToolCallID: "c2", ToolName: "edit_file"},
		{Seq: 7, ID: "message-7-0", Kind: "tool_call", Role: "assistant", Content: "", ToolCalls: []port.RowToolCall{{ID: "c3", Name: "read_file", Arguments: "{}"}}},
		{Seq: 8, ID: "message-8", Kind: "tool_output", Role: "tool", Content: "after", ToolCallID: "c3", ToolName: "read_file"},
		{Seq: 9, ID: "message-9", Kind: "llm", Role: "assistant", Content: "final reply message 9"},
	}
	msgs := projectDurableRows(rows)
	found9 := false
	for _, m := range msgs {
		if m.ID == "message-9" && m.Content == "final reply message 9" {
			found9 = true
		}
	}
	if !found9 {
		t.Fatalf("projectDurableRows dropped message-9: %+v", msgs)
	}
	richRows := []protocol.Message{
		{ID: "message-2", Role: "user", Content: "read and edit"},
		{ID: "message-3", Role: "assistant", Content: "checking"},
		{ID: "message-4", Role: "tool", Tool: &protocol.ToolCall{ID: "c1", Name: "read_file"}},
		{ID: "message-5", Role: "tool_result", Content: "before", Tool: &protocol.ToolCall{ID: "c1", Name: "read_file"}},
		{ID: "message-6", Role: "assistant", Content: "editing"},
		{ID: "message-7", Role: "tool", Tool: &protocol.ToolCall{ID: "c2", Name: "edit_file"}},
		{ID: "message-8", Role: "tool_result", Content: "ok", Tool: &protocol.ToolCall{ID: "c2", Name: "edit_file"}},
		{ID: "message-9", Role: "tool", Tool: &protocol.ToolCall{ID: "c3", Name: "read_file"}},
		{ID: "message-10", Role: "tool_result", Content: "after", Tool: &protocol.ToolCall{ID: "c3", Name: "read_file"}},
		{ID: "message-11", Role: "assistant", Content: "final reply message 9"},
	}
	merged := mergeProjectedConversation(msgs, richRows)
	foundMerged9 := false
	for _, m := range merged {
		if m.ID == "message-9" && m.Content == "final reply message 9" {
			foundMerged9 = true
		}
	}
	if !foundMerged9 {
		t.Fatalf("mergeProjectedConversation dropped message-9: %+v", merged)
	}
}

func TestMergeMatchedProjectedRowPreservesPageContentWhenRichIsEmpty(t *testing.T) {
	page := protocol.Message{
		ID:       "message-9",
		Role:     "assistant",
		Content:  "已用 read_file 读取并用 edit_file 将内容改为 hello final after，并回读确认。",
		EventSeq: 9,
		Kind:     "llm",
	}
	rich := protocol.Message{
		ID:      "message-9",
		Role:    "assistant",
		Content: "",
	}
	got := mergeMatchedProjectedRow(rich, page)
	if got.Content != page.Content {
		t.Fatalf("empty rich.Content wiped out durable page.Content: got=%q want=%q", got.Content, page.Content)
	}
}
