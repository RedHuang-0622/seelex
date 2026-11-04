// Package messageadapter owns the single conversion from Seele provider
// messages to the Seelex engine-message contract.
package messageadapter

import (
	"github.com/RedHuang-0622/Seele/types"
	"github.com/RedHuang-0622/seelex/contract"
)

func Adapt(messages []types.Message) []contract.EngineMessage {
	result := make([]contract.EngineMessage, 0, len(messages))
	for _, message := range messages {
		adapted := contract.EngineMessage{
			Role: message.Role, ReasoningContent: message.ReasoningContent,
			ToolCallID: message.ToolCallID, Name: message.Name,
		}
		if message.Content != nil {
			adapted.Content = *message.Content
			adapted.ContentSet = true
		}
		adapted.ToolCalls = make([]contract.EngineToolCall, 0, len(message.ToolCalls))
		for _, call := range message.ToolCalls {
			adapted.ToolCalls = append(adapted.ToolCalls, contract.EngineToolCall{
				ID: call.ID, Name: call.Function.Name, Arguments: call.Function.Arguments,
			})
		}
		result = append(result, adapted)
	}
	return result
}
