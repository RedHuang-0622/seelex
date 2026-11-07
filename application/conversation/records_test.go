package conversation

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

func TestMainRecordsPreserveOrderAndToolRows(t *testing.T) {
	records := MainRecords([]protocol.Message{
		{ID: "u1", Role: "user", Content: "question"},
		{
			ID: "a1", Role: "assistant", Content: "answer", ReasoningContent: "reason",
			Tool: &protocol.ToolCall{ID: "call-1", Name: "bash", Arguments: "{}", Result: "ok", Status: dto.ToolEventSuccess},
		},
	})
	kinds := []dto.ConversationRecordKind{
		dto.ConversationRecordUser,
		dto.ConversationRecordReasoning,
		dto.ConversationRecordAssistant,
		dto.ConversationRecordToolCall,
		dto.ConversationRecordToolResult,
	}
	if len(records) != len(kinds) {
		t.Fatalf("records = %#v", records)
	}
	for index, kind := range kinds {
		if records[index].Kind != kind {
			t.Fatalf("record %d kind = %q, want %q", index, records[index].Kind, kind)
		}
	}
}

// TestMainRecordsCarryToolKind：kind 判据的唯一落点在 backend/tool/registry，这里只
// 钉"记录承载"——tool_call 与 tool_result 两帧同值，旧消息（Tool.Kind 为空）不编造。
func TestMainRecordsCarryToolKind(t *testing.T) {
	records := MainRecords([]protocol.Message{
		{
			ID: "a1", Role: "assistant",
			Tool: &protocol.ToolCall{ID: "call-1", Name: "computer_click", Kind: "computer", Status: dto.ToolEventSuccess},
		},
		{
			ID: "a2", Role: "assistant",
			Tool: &protocol.ToolCall{ID: "call-2", Name: "bash", Status: dto.ToolEventSuccess},
		},
	})
	if len(records) != 4 { // [assistant a1, tool_call(computer), assistant a2, tool_call(bash)]
		t.Fatalf("records = %#v", records)
	}
	if records[1].ToolKind != "computer" {
		t.Fatalf("tool_call ToolKind = %q, want computer", records[1].ToolKind)
	}
	if records[3].ToolKind != "" {
		t.Fatalf("legacy frame ToolKind = %q, want empty (不编造类别)", records[3].ToolKind)
	}
}

func TestMainRecoveryClassifiesLiveColdAndInterrupted(t *testing.T) {
	if got := MainRecovery(protocol.SessionSnapshot{Resident: true}); got != dto.RecoveryLive {
		t.Fatalf("live = %q", got)
	}
	if got := MainRecovery(protocol.SessionSnapshot{}); got != dto.RecoveryCold {
		t.Fatalf("cold = %q", got)
	}
	if got := MainRecovery(protocol.SessionSnapshot{
		Session: protocol.SessionState{Status: protocol.SessionStatusRunning},
	}); got != dto.RecoveryInterrupted {
		t.Fatalf("interrupted = %q", got)
	}
}
