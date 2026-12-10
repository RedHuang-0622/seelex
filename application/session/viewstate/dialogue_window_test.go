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

// TestDurableConversationCountMatchesProtocol 钉住"同一判据只有一份实现"：
// 本包的对话游标计数与契约层对**同一份输入**必须给出同一个数。
//
// 2026-12-10 前两份实现已漂移：`contract/protocol` 只排除 system，本包还排除
// tool/tool_result 工具轮——GUI 的 offset+visible==total 等价式据此会与宿主计数
// 对不上。现在本包转发到 `protocol.DurableConversationCount`，这条用例把
// "viewstate 不许再长出自己的判据"钉住（AGENTS.md §8 跨实现一致性用例）。
func TestDurableConversationCountMatchesProtocol(t *testing.T) {
	rows := []protocol.Message{
		{Role: "system", Content: "bootstrap"},
		{Role: "user", Content: "q1"},
		{Role: "assistant", Content: "a1"},
		{Role: "tool", Content: "tool output"},
		{Role: "assistant", Tool: &protocol.ToolCall{ID: "call-1", Name: "read"}},
		{Role: "tool_result", Content: "result"},
		{Role: "user", Content: "q2"},
	}
	got, want := DurableConversationCount(rows), protocol.DurableConversationCount(rows)
	if got != want {
		t.Fatalf("viewstate.DurableConversationCount = %d，protocol = %d：判据出现第二份实现", got, want)
	}
	if want != 3 {
		t.Fatalf("protocol.DurableConversationCount = %d，want 3（system 引导行与工具轮不占游标）", want)
	}
}

func TestDialogueOnlyWindowAccountingPreservesTurnsAcross150ToolCalls(t *testing.T) {
	messages := []protocol.Message{
		{ID: "sys-1", Role: "system", Content: "bootstrap"},
		{ID: "u-1", Role: "user", Content: "turn 1"},
		{ID: "a-1", Role: "assistant", Content: "answer 1"},
		{ID: "u-2", Role: "user", Content: "turn 2"},
		{ID: "a-2", Role: "assistant", Content: "calling tools"},
	}
	for i := 0; i < 160; i++ {
		messages = append(messages,
			protocol.Message{
				ID:   fmt.Sprintf("tc-%d", i),
				Role: "tool",
				Tool: &protocol.ToolCall{ID: fmt.Sprintf("call-%d", i), Name: "read_file"},
			},
			protocol.Message{
				ID:      fmt.Sprintf("tr-%d", i),
				Role:    "tool_result",
				Content: "ok",
				Tool:    &protocol.ToolCall{ID: fmt.Sprintf("call-%d", i), Name: "read_file"},
			},
		)
	}
	messages = append(messages,
		protocol.Message{ID: "a-3", Role: "assistant", Content: "done with tools"},
	)

	if got := DurableConversationCount(messages); got != 5 {
		t.Fatalf("DurableConversationCount = %d, want 5 dialogue messages", got)
	}

	// Window = 4 dialogue messages: should keep u-1? No, 4 dialogue messages from tail are a-1, u-2, a-2, a-3,
	// plus all 320 tool/tool_result messages between a-2 and a-3, plus sys-1.
	tail := BoundConversationTail(messages, 4)
	if got := DurableConversationCount(tail); got != 4 {
		t.Fatalf("tail dialogue count = %d, want 4", got)
	}
	if tail[0].ID != "sys-1" || tail[1].ID != "a-1" || tail[len(tail)-1].ID != "a-3" {
		t.Fatalf("unexpected tail boundaries: first=%q second=%q last=%q", tail[0].ID, tail[1].ID, tail[len(tail)-1].ID)
	}
	if len(tail) != 1+4+320 {
		t.Fatalf("tail len = %d, want %d (1 system + 4 dialogue + 320 tool rows)", len(tail), 1+4+320)
	}

	// BoundConversationHead with window = 4 keeps sys-1, u-1, a-1, u-2, a-2, and all 320 tool rows belonging to a-2.
	head := BoundConversationHead(messages, 4)
	if got := DurableConversationCount(head); got != 4 {
		t.Fatalf("head dialogue count = %d, want 4", got)
	}
	if len(head) != 1+4+320 {
		t.Fatalf("head len = %d, want %d (1 system + 4 dialogue + 320 tool rows)", len(head), 1+4+320)
	}
}

func TestAppendMessageLockedForDoesNotEvictDialogueWith150ToolCalls(t *testing.T) {
	domain := session.NewDomain()
	defer domain.Close()
	unit, err := session.NewSessionUnit("s-tools")
	if err != nil {
		t.Fatal(err)
	}
	domain.Register(unit)

	coordinator := NewCoordinator(Deps{
		Core:   state.New(contract.Dependencies{}),
		Units:  domain,
		Tasks:  sessionRuntimeTasks{},
		Limits: func() dto.ViewLimits { return dto.ViewLimits{HistoryWindow: 4} },
	})

	coordinator.ViewMu.Lock()
	defer coordinator.ViewMu.Unlock()
	coordinator.Snapshot.Session.ID = "s-tools"

	coordinator.AppendMessageLockedFor("s-tools", "user", "hello", nil)
	coordinator.AppendMessageLockedFor("s-tools", "assistant", "running tools", nil)
	for i := 0; i < 155; i++ {
		coordinator.AppendMessageLockedFor("s-tools", "tool", "", &protocol.ToolCall{
			ID:   fmt.Sprintf("call-%d", i),
			Name: "bash",
		})
		coordinator.AppendMessageLockedFor("s-tools", "tool_result", "ok", &protocol.ToolCall{
			ID:   fmt.Sprintf("call-%d", i),
			Name: "bash",
		})
	}
	coordinator.AppendMessageLockedFor("s-tools", "assistant", "finished", nil)

	var (
		totalMessages  int
		historyOffset  int
		hasMoreHistory bool
		conversation   []protocol.Message
	)
	coordinator.SessionViewReadLocked("s-tools", func(view *session.View) {
		totalMessages = view.TotalMessages
		historyOffset = view.HistoryOffset
		hasMoreHistory = view.HasMoreHistory
		conversation = append([]protocol.Message(nil), view.Conversation...)
	})

	if totalMessages != 3 {
		t.Fatalf("TotalMessages = %d, want 3 dialogue messages", totalMessages)
	}
	if historyOffset != 0 {
		t.Fatalf("HistoryOffset = %d, want 0", historyOffset)
	}
	if hasMoreHistory {
		t.Fatal("HasMoreHistory = true, want false")
	}
	if DurableConversationCount(conversation) != 3 {
		t.Fatalf("visible dialogue count = %d, want 3", DurableConversationCount(conversation))
	}
	if len(conversation) != 3+310 {
		t.Fatalf("Conversation len = %d, want %d", len(conversation), 3+310)
	}
}
