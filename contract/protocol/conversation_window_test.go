package model

import "testing"

// TestDurableConversationCountExcludesToolTurns 钉住对话游标的计数判据：
// system 引导行与工具轮（tool / tool_result，以及只带 Tool 调用、没有正文/思考的
// 占位行）都不占对话窗口与游标计数——它们不是"用户看得到的一来一回"。
//
// 这条与 `application/session/viewstate` 的同一判据必须逐字一致（2026-12-10 起
// viewstate 直接调用本函数，唯一实现在契约层）：此前契约层的实现只排除 system、
// viewstate 还排除工具轮，两份实现已经漂移，GUI 的窗口 offset 与宿主计数会因此
// 对不上。
func TestDurableConversationCountExcludesToolTurns(t *testing.T) {
	rows := []Message{
		{Role: "system", Content: "bootstrap"},
		{Role: "user", Content: "q1"},
		{Role: "assistant", Content: "a1"},
		{Role: "tool", Content: "tool output"},
		{Role: "assistant", Tool: &ToolCall{ID: "call-1", Name: "read"}},
		{Role: "tool_result", Content: "result"},
		{Role: "user", Content: "q2"},
	}
	if got := DurableConversationCount(rows); got != 3 {
		t.Fatalf("durable count = %d, want 3（system 引导行与工具轮不占对话游标）", got)
	}
}

func TestConversationWindowKeepsSystemAndDurableRowsSeparately(t *testing.T) {
	rows := []Message{
		{Role: "system", Content: "system-1"},
		{Role: "user", Content: "user-1"},
		{Role: "assistant", Content: "assistant-1"},
		{Role: "system", Content: "system-2"},
		{Role: "user", Content: "user-2"},
	}

	tail := BoundConversationTail(rows, 1)
	if len(tail) != 2 || tail[0].Role != "system" || tail[1].Content != "user-2" {
		t.Fatalf("tail = %+v, want last system + last durable row", tail)
	}
	if got := DurableConversationCount(tail); got != 1 {
		t.Fatalf("durable count = %d, want 1", got)
	}

	head := BoundConversationHead(rows, 1)
	if len(head) != 2 || head[0].Content != "system-1" || head[1].Content != "user-1" {
		t.Fatalf("head = %+v, want first system + first durable row", head)
	}
}
