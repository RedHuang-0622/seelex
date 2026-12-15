package view_state

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// referenceBoundConversationTail 是优化前的逐元素实现，仅作为一致性 golden：
// 优化后的 conversationTailCutoffs 必须对同一输入给出完全相同的结果
// （AGENTS.md §8 跨实现一致性用例）。
func referenceBoundConversationTail(messages []protocol.Message, window int) []protocol.Message {
	if window <= 0 {
		return nil
	}
	keep := make([]bool, len(messages))
	dialogue, system, keptCount := 0, 0, 0
	for index := len(messages) - 1; index >= 0; index-- {
		message := messages[index]
		if message.Role == "system" {
			if system < window {
				keep[index] = true
				system++
				keptCount++
			}
			continue
		}
		if dialogue < window {
			keep[index] = true
			keptCount++
			if IsDialogueMessage(message) {
				dialogue++
			}
		}
	}
	bounded := make([]protocol.Message, 0, keptCount)
	for index, message := range messages {
		if keep[index] {
			bounded = append(bounded, message)
		}
	}
	return bounded
}

func windowTestMessages() []protocol.Message {
	return []protocol.Message{
		{ID: "sys-1", Role: "system"},
		{ID: "u-1", Role: "user"},
		{ID: "a-1", Role: "assistant"},
		{ID: "sys-2", Role: "system"},
		{ID: "t-1", Role: "tool"},
		{ID: "u-2", Role: "user"},
		{ID: "sys-3", Role: "system"},
		{ID: "a-2", Role: "assistant", Tool: &protocol.ToolCall{ID: "call"}},
		{ID: "tr-1", Role: "tool_result"},
		{ID: "u-3", Role: "user"},
	}
}

func TestBoundConversationTailMatchesReferenceGolden(t *testing.T) {
	rows := windowTestMessages()
	for window := -1; window <= len(rows)+2; window++ {
		want := referenceBoundConversationTail(rows, window)
		if got := BoundConversationTail(rows, window); !reflect.DeepEqual(got, want) {
			t.Fatalf("window=%d:\n got %#v\nwant %#v", window, got, want)
		}
	}
	// 随机形状：system / 对话 / 工具行交错，覆盖非后缀裁剪场景。
	rng := rand.New(rand.NewSource(17))
	for trial := 0; trial < 200; trial++ {
		length := rng.Intn(40)
		rows := make([]protocol.Message, 0, length)
		for index := 0; index < length; index++ {
			role := []string{"system", "user", "assistant", "tool", "tool_result"}[rng.Intn(5)]
			rows = append(rows, protocol.Message{ID: fmt.Sprintf("m-%d", index), Role: role})
		}
		window := rng.Intn(6)
		want := referenceBoundConversationTail(rows, window)
		before := make([]protocol.Message, len(rows))
		copy(before, rows)
		got := BoundConversationTail(rows, window)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("trial=%d window=%d rows=%#v: got %#v want %#v", trial, window, rows, got, want)
		}
		if !reflect.DeepEqual(rows, before) {
			t.Fatalf("BoundConversationTail mutated its input slice")
		}
	}
}

func TestBoundConversationTailAllocatesOnlyOutputSlice(t *testing.T) {
	rows := benchmarkConversationRows(80, 160)
	// 优化前每次调用分配 keep 布尔表 + 输出切片（2 allocs）；优化后只剩输出切片。
	allocs := testing.AllocsPerRun(10, func() {
		_ = BoundConversationTail(rows, 40)
	})
	if allocs > 1 {
		t.Fatalf("BoundConversationTail allocs = %v, want <= 1 (only output slice)", allocs)
	}
}
