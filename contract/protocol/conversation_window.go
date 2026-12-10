package model

import "strings"

// IsToolTurnMessage reports whether a projected message represents a tool turn
// (a tool/tool_result row, or a call placeholder that carries only Tool metadata
// without any visible body or reasoning).
//
// 它是工具轮判据的**唯一实现**：`application/session/viewstate` 与本包的窗口
// 计数都调用它。判据必须在契约层而不是某个应用包里，因为 GUI 也要按同一口径
// 算可见窗口（2026-12-10：gui 直接消费本包，不再 import application/viewstate）。
func IsToolTurnMessage(message Message) bool {
	if message.Role == "tool" || message.Role == "tool_result" {
		return true
	}
	return message.Tool != nil && strings.TrimSpace(message.Content) == "" && strings.TrimSpace(message.ReasoningContent) == ""
}

// IsDialogueMessage reports whether a message counts as a dialogue turn in
// conversation window accounting (user and assistant dialogue turns, excluding
// system bootstrap rows and tool turns).
func IsDialogueMessage(message Message) bool {
	return message.Role != "system" && !IsToolTurnMessage(message)
}

// DurableConversationCount returns the number of visible rows that participate
// in durable history offsets. System bootstrap rows and tool turns do not
// consume offsets.
//
// 与 viewstate 的历史口径一致（工具轮不占对话游标）；此前这里只排除 system，
// 两份实现漂移会让 GUI 的 offset+visible==total 等价式失效。
func DurableConversationCount(messages []Message) int {
	count := 0
	for _, message := range messages {
		if IsDialogueMessage(message) {
			count++
		}
	}
	return count
}

// BoundConversationTail keeps the tail window with system and durable rows
// counted independently.
func BoundConversationTail(messages []Message, window int) []Message {
	if window <= 0 {
		return nil
	}
	keep := make([]bool, len(messages))
	nonSystem, system := 0, 0
	for index := len(messages) - 1; index >= 0; index-- {
		if messages[index].Role == "system" {
			if system < window {
				keep[index] = true
				system++
			}
			continue
		}
		if nonSystem < window {
			keep[index] = true
			nonSystem++
		}
	}
	bounded := make([]Message, 0, nonSystem+system)
	for index, message := range messages {
		if keep[index] {
			bounded = append(bounded, message)
		}
	}
	return bounded
}

// BoundConversationHead keeps the head window with system and durable rows
// counted independently.
func BoundConversationHead(messages []Message, window int) []Message {
	if window <= 0 {
		return nil
	}
	bounded := make([]Message, 0, min(len(messages), window*2))
	nonSystem, system := 0, 0
	for _, message := range messages {
		if message.Role == "system" {
			if system < window {
				bounded = append(bounded, message)
				system++
			}
			continue
		}
		if nonSystem < window {
			bounded = append(bounded, message)
			nonSystem++
		}
	}
	return bounded
}
