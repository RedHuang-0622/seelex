package session_runtime

import (
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

func TestProjectConversationEventsPreservesVisibleFields(t *testing.T) {
	createdAt := time.Date(2026, 10, 28, 9, 0, 0, 0, time.UTC)
	events := []protocol.TranscriptEvent{
		{Seq: 2, Role: "user", Content: "question", CreatedAt: createdAt},
		{Seq: 3, Role: "system", Content: "system"},
		{Seq: 4, Role: "user", Content: "<!-- seelex:internal -->internal"},
		{Seq: 5, Role: "assistant", RoleName: protocol.RoleNameTL, Content: "advisor"},
		{
			Seq: 6, Role: "assistant", Kind: protocol.TranscriptEventKindLLM,
			Content: "answer", ReasoningContent: "reasoning", CreatedAt: createdAt,
			RoleName: protocol.RoleNameMain, RoleSessionID: "main", RoundID: 7, UnitSeq: 8,
			ConfigRole: "agent", ConfigModel: "model-a", ConfigProvider: "provider-a",
			ToolCalls: []protocol.TranscriptToolCall{
				{ID: "call-a", Name: "read", Arguments: `{"path":"a"}`},
				{ID: "call-b", Name: "write", Arguments: `{"path":"b"}`},
			},
		},
		{
			Seq: 9, Role: "tool", Kind: protocol.TranscriptEventKindToolOutput,
			Content: "result", ToolCallID: "call-a", Name: "read", CreatedAt: createdAt,
			RoleName: protocol.RoleNameMain, RoleSessionID: "main", RoundID: 7, UnitSeq: 8,
		},
	}

	messages := ProjectConversationEvents(events, ConversationProjectionPolicy{
		IsInternal: func(content string) bool {
			return strings.Contains(content, "<!-- seelex:internal -->")
		},
	})
	if len(messages) != 5 {
		t.Fatalf("messages = %#v, want 5 visible messages", messages)
	}
	if got := messages[0]; got.ID != "message-2" || got.Role != "user" || got.EventSeq != 2 {
		t.Fatalf("user message = %#v", got)
	}
	if got := messages[1]; got.ID != "message-6" || got.Content != "answer" ||
		got.ReasoningContent != "reasoning" || got.RoleName != protocol.RoleNameMain ||
		got.RoleSessionID != "main" || got.RoundID != 7 || got.UnitSeq != 8 ||
		got.ConfigRole != "agent" || got.ConfigModel != "model-a" || got.ConfigProvider != "provider-a" {
		t.Fatalf("assistant message = %#v", got)
	}
	if got := messages[2]; got.ID != "message-6-0" || got.Role != "tool" ||
		got.Tool == nil || got.Tool.ID != "call-a" || got.Tool.Status != dto.ToolEventSuccess {
		t.Fatalf("first tool call = %#v", got)
	}
	if got := messages[3]; got.ID != "message-6-1" || got.Tool == nil || got.Tool.ID != "call-b" {
		t.Fatalf("second tool call = %#v", got)
	}
	if got := messages[4]; got.ID != "message-9" || got.Role != "tool_result" ||
		got.Tool == nil || got.Tool.ID != "call-a" || got.Tool.Result != "result" {
		t.Fatalf("tool result = %#v", got)
	}
}

// TestProjectConversationEventsMarksUnpairedToolCallsUnknown 是 2026-11-12
// "轨迹页/对话页工具调用永久运行中"事故的历史侧修复：回合被杀/结果丢失时，
// transcript 里留下没有 tool_output 行的 tool_call——历史投影把它标成 success
// 是在撒谎。没有结果行的调用必须投成 ToolEventUnknown（前端呈现"状态未知"），
// 配到结果行的调用维持 success（错误语义由结果行携带、前端按行合并）。
func TestProjectConversationEventsMarksUnpairedToolCallsUnknown(t *testing.T) {
	createdAt := time.Date(2026, 11, 12, 21, 6, 45, 0, time.UTC)
	events := []protocol.TranscriptEvent{
		{
			Seq: 2, Role: "assistant", Kind: protocol.TranscriptEventKindToolCall,
			CreatedAt: createdAt,
			ToolCalls: []protocol.TranscriptToolCall{
				{ID: "call-paired", Name: "bash", Arguments: `{"cmd":"ls"}`},
				{ID: "call-orphan", Name: "bash", Arguments: `{"cmd":"curl"}`},
			},
		},
		{
			Seq: 3, Role: "tool", Kind: protocol.TranscriptEventKindToolOutput,
			Content: `{"exit_code":0}`, ToolCallID: "call-paired", Name: "bash",
			CreatedAt: createdAt,
		},
	}

	messages := ProjectConversationEvents(events, ConversationProjectionPolicy{})
	toolRows := make([]*protocol.ToolCall, 0, len(messages))
	for _, message := range messages {
		if message.Tool != nil {
			toolRows = append(toolRows, message.Tool)
		}
	}
	if len(toolRows) != 3 { // 两条调用行 + 一条结果行
		t.Fatalf("tool rows = %d, want 3", len(toolRows))
	}
	if got := toolRows[0]; got.ID != "call-paired" || got.Status != dto.ToolEventSuccess {
		t.Fatalf("配到结果行的调用 = %#v, want success", got)
	}
	if got := toolRows[1]; got.ID != "call-orphan" || got.Status != dto.ToolEventUnknown {
		t.Fatalf("没有结果行的调用 = %#v, want unknown（不许谎报 success）", got)
	}
	if got := toolRows[2]; got.ID != "call-paired" || got.Status != dto.ToolEventSuccess {
		t.Fatalf("结果行 = %#v, want success", got)
	}
}
