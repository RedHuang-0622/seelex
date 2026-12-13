package gui

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

type stubSubagentDetailConversation struct {
	viewRef dto.ConversationSessionRef
	viewReq dto.ConversationViewRequest
	page    dto.SessionRecordPage
	err     error
	calls   int
}

func (s *stubSubagentDetailConversation) View(_ context.Context, ref dto.ConversationSessionRef, req dto.ConversationViewRequest) (dto.SessionRecordPage, error) {
	s.calls++
	s.viewRef = ref
	s.viewReq = req
	return s.page, s.err
}

func (s *stubSubagentDetailConversation) Chat(context.Context, dto.ConversationSessionRef, dto.ConversationChatRequest) (dto.ChatReceipt, error) {
	return dto.ChatReceipt{}, nil
}

func (s *stubSubagentDetailConversation) Recover(context.Context, dto.ConversationSessionRef) (dto.SessionRecovery, error) {
	return dto.SessionRecovery{}, nil
}

func TestBridgeSubagentSessionDetailFallsBackToConversationInSplitMode(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC)
	conv := &stubSubagentDetailConversation{
		page: dto.SessionRecordPage{
			SessionID: "child-sess-1",
			Status:    "running",
			Records: []dto.ConversationRecord{
				{
					ID:      "r-1",
					Kind:    dto.ConversationRecordUser,
					Role:    "user",
					Content: "调研模块 A",
					At:      now,
				},
				{
					ID:        "r-2:reasoning",
					Kind:      dto.ConversationRecordReasoning,
					Role:      "assistant",
					Reasoning: "先读目录",
					At:        now.Add(time.Second),
				},
				{
					ID:      "r-2",
					Kind:    dto.ConversationRecordAssistant,
					Role:    "assistant",
					Content: "已完成初步调研",
					At:      now.Add(2 * time.Second),
				},
				{
					ID:         "r-3:call",
					Kind:       dto.ConversationRecordToolCall,
					Role:       "assistant",
					ToolName:   "read_file",
					ToolCallID: "tc-1",
					Content:    `{"path":"README.md"}`,
					Status:     dto.ToolEventSuccess.String(),
					At:         now.Add(3 * time.Second),
				},
				{
					ID:         "r-3:result",
					Kind:       dto.ConversationRecordToolResult,
					Role:       "tool",
					ToolName:   "read_file",
					ToolCallID: "tc-1",
					Content:    "file content",
					Status:     dto.ToolEventSuccess.String(),
					At:         now.Add(4 * time.Second),
				},
			},
		},
	}

	bridge := &Bridge{
		ctx: context.Background(),
		deps: Dependencies{
			Subagents:    newUnwiredSubagentInspector(),
			Conversation: conv,
		},
	}

	detail, err := bridge.SubagentSessionDetail("child-sess-1", "parent-sess-1")
	if err != nil {
		t.Fatalf("SubagentSessionDetail fallback failed: %v", err)
	}
	if detail == nil {
		t.Fatal("SubagentSessionDetail returned nil detail")
	}
	if conv.calls != 1 {
		t.Fatalf("Conversation.View calls = %d, want 1", conv.calls)
	}
	if conv.viewRef.Kind != dto.ConversationMain || conv.viewRef.SessionID != "child-sess-1" {
		t.Fatalf("Conversation.View ref = %+v, want kind=main session_id=child-sess-1", conv.viewRef)
	}
	if conv.viewReq.Offset != 0 || conv.viewReq.Limit != 200 {
		t.Fatalf("Conversation.View req = %+v, want offset=0 limit=200", conv.viewReq)
	}
	if detail.SessionID != "child-sess-1" {
		t.Fatalf("detail.SessionID = %q, want child-sess-1", detail.SessionID)
	}
	if !detail.Running || detail.Status != protocol.NodeRunning {
		t.Fatalf("detail running/status = (%v, %q), want (true, running)", detail.Running, detail.Status)
	}
	if len(detail.Conversation) < 3 {
		t.Fatalf("detail.Conversation len = %d, want >= 3: %+v", len(detail.Conversation), detail.Conversation)
	}
	if detail.Conversation[0].Role != "user" || detail.Conversation[0].Content != "调研模块 A" {
		t.Fatalf("first message = %+v", detail.Conversation[0])
	}
}

func TestBridgeSubagentSessionDetailFallbackUsesSessionIDWhenNodeIDEmpty(t *testing.T) {
	t.Parallel()

	conv := &stubSubagentDetailConversation{
		page: dto.SessionRecordPage{
			SessionID: "child-sess-2",
			Status:    "completed",
			Records: []dto.ConversationRecord{
				{ID: "m-1", Kind: dto.ConversationRecordAssistant, Role: "assistant", Content: "done"},
			},
		},
	}
	bridge := &Bridge{
		ctx: context.Background(),
		deps: Dependencies{
			Subagents:    newUnwiredSubagentInspector(),
			Conversation: conv,
		},
	}

	detail, err := bridge.SubagentSessionDetail("", "child-sess-2")
	if err != nil {
		t.Fatalf("SubagentSessionDetail failed: %v", err)
	}
	if conv.viewRef.SessionID != "child-sess-2" {
		t.Fatalf("Conversation.View ref.SessionID = %q, want child-sess-2", conv.viewRef.SessionID)
	}
	if detail.Running || detail.Status != protocol.NodeCompleted {
		t.Fatalf("detail running/status = (%v, %q), want (false, completed)", detail.Running, detail.Status)
	}
}

func TestBridgeSubagentSessionDetailReturnsErrorWhenBothFail(t *testing.T) {
	t.Parallel()

	conv := &stubSubagentDetailConversation{
		err: errors.New("session not found"),
	}
	bridge := &Bridge{
		ctx: context.Background(),
		deps: Dependencies{
			Subagents:    newUnwiredSubagentInspector(),
			Conversation: conv,
		},
	}

	_, err := bridge.SubagentSessionDetail("missing-child", "parent-sess-1")
	if err == nil {
		t.Fatal("expected error when both Subagents and Conversation fail")
	}
	if conv.calls != 1 || conv.viewRef.SessionID != "missing-child" {
		t.Fatalf("should only attempt child nodeID, not parent sessionID: calls=%d ref=%+v", conv.calls, conv.viewRef)
	}
}
