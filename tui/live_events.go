package tui

import (
	"encoding/json"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	kernelevent "github.com/RedHuang-0622/seelex/kernel/event"
)

// applyLiveEvent folds the same semantic events consumed by the GUI into the
// TUI snapshot. A full snapshot remains the recovery boundary; ordinary stream,
// tool, runtime and interaction updates do not issue session.snapshot calls.
func (model *Model) applyLiveEvent(envelope kernelevent.Event) bool {
	if model == nil || envelope.Kind == kernelevent.EventResyncRequired {
		return false
	}
	if envelope.SessionID != "" && model.snapshot.Session.ID != "" &&
		envelope.SessionID != model.snapshot.Session.ID {
		return true
	}
	switch envelope.Kind {
	case kernelevent.EventKind(contracthub.HostEventTurnStarted):
		var payload contracthub.TurnStartedPayload
		if json.Unmarshal(envelope.Payload, &payload) != nil || payload.TurnID == "" {
			return false
		}
		model.snapshot.Chat.Running = true
		model.snapshot.Chat.RequestID = payload.TurnID
		model.snapshot.Chat.StartedAt = time.Now().UTC()
		if payload.Input != "" {
			model.snapshot.Conversation = upsertLiveMessage(model.snapshot.Conversation, protocol.Message{
				ID: "turn:" + payload.TurnID + ":user", Role: "user", Content: payload.Input,
			})
		}
		return true
	case kernelevent.EventKind(contracthub.HostEventItemDelta):
		var payload contracthub.ItemDeltaPayload
		if json.Unmarshal(envelope.Payload, &payload) != nil || payload.TurnID == "" || payload.Delta == "" {
			return false
		}
		id := "turn:" + payload.TurnID + ":assistant"
		index := liveMessageIndex(model.snapshot.Conversation, id)
		if index < 0 {
			model.snapshot.Conversation = append(model.snapshot.Conversation, protocol.Message{
				ID: id, Role: "assistant", Content: payload.Delta,
			})
		} else {
			model.snapshot.Conversation[index].Content += payload.Delta
		}
		return true
	case kernelevent.EventMessageAdded, kernelevent.EventToolStarted, kernelevent.EventToolCompleted:
		var message protocol.Message
		if json.Unmarshal(envelope.Payload, &message) != nil || message.ID == "" {
			return false
		}
		model.snapshot.Conversation = upsertLiveMessage(model.snapshot.Conversation, message)
		return true
	case kernelevent.EventMessageDelta:
		var payload kernelevent.MessageDelta
		if json.Unmarshal(envelope.Payload, &payload) != nil || payload.MessageID == "" {
			return false
		}
		index := liveMessageIndex(model.snapshot.Conversation, payload.MessageID)
		if index < 0 {
			model.snapshot.Conversation = append(model.snapshot.Conversation, protocol.Message{
				ID: payload.MessageID, Role: "assistant", Content: payload.Delta,
				ReasoningContent: payload.ReasoningContent,
			})
			return true
		}
		model.snapshot.Conversation[index].Content += payload.Delta
		if payload.ReasoningContent != "" {
			model.snapshot.Conversation[index].ReasoningContent = payload.ReasoningContent
		}
		return true
	case kernelevent.EventChatChanged:
		var chat protocol.ChatState
		if json.Unmarshal(envelope.Payload, &chat) != nil {
			return false
		}
		model.snapshot.Chat = chat
		return true
	case kernelevent.EventRuntimeChanged:
		var runtime protocol.RuntimeState
		if json.Unmarshal(envelope.Payload, &runtime) != nil {
			return false
		}
		model.snapshot.Runtime = runtime
		return true
	case kernelevent.EventBoardChanged:
		var changed protocol.BoardChanged
		if json.Unmarshal(envelope.Payload, &changed) != nil || !changed.Board.IsKnown() {
			return false
		}
		if model.boards == nil {
			model.boards = make(map[protocol.BoardKind]protocol.BoardSnapshot)
			for _, board := range model.snapshot.Runtime.Boards {
				if board.Board.IsKnown() {
					model.boards[board.Board] = board
				}
			}
		}
		model.boards[changed.Board] = protocol.ApplyBoardChanged(model.boards[changed.Board], changed)
		boards := make([]protocol.BoardSnapshot, 0, len(model.boards))
		for _, kind := range protocol.BoardKinds() {
			if board, ok := model.boards[kind]; ok {
				boards = append(boards, board)
			}
		}
		model.snapshot.Runtime.Boards = boards
		model.snapshot.Runtime.WorkTable = protocol.ComposeWorkItems(boards)
		if changed.Board == protocol.BoardSubagent {
			var tree []dto.SubAgentTreeNode
			if json.Unmarshal(changed.Payload, &tree) == nil {
				model.snapshot.Runtime.SubAgentTree = tree
			}
		}
		if changed.Board == protocol.BoardTeamwork {
			var team dto.TeamworkBoardView
			if json.Unmarshal(changed.Payload, &team) == nil {
				model.snapshot.Runtime.TeamworkBoard = &team
			}
		}
		return true
	case kernelevent.EventTaskChanged:
		var update protocol.TaskChangedEvent
		if json.Unmarshal(envelope.Payload, &update) != nil || update.TaskID == "" {
			return false
		}
		index := liveWorkItemIndex(model.snapshot.Runtime.WorkTable, update.TaskID)
		if index < 0 {
			model.snapshot.Runtime.WorkTable = append(model.snapshot.Runtime.WorkTable, update.Task)
		} else {
			model.snapshot.Runtime.WorkTable[index] = update.Task
		}
		return true
	case kernelevent.EventSubagentChanged:
		var update protocol.SubagentEvent
		if json.Unmarshal(envelope.Payload, &update) != nil || update.NodeID == "" {
			return false
		}
		if model.snapshot.Runtime.Plan == nil {
			model.snapshot.Runtime.Plan = &protocol.PlanState{}
		}
		index := livePlanNodeIndex(model.snapshot.Runtime.Plan.Nodes, update.NodeID)
		if index < 0 {
			model.snapshot.Runtime.Plan.Nodes = append(model.snapshot.Runtime.Plan.Nodes, update.Node)
		} else {
			model.snapshot.Runtime.Plan.Nodes[index] = update.Node
		}
		if string(update.PlanStatus) != "" {
			model.snapshot.Runtime.Plan.Status = update.PlanStatus
		}
		model.snapshot.Runtime.Plan.Progress = update.Progress
		return true
	case kernelevent.EventInteractionOpened:
		var interaction protocol.Interaction
		if json.Unmarshal(envelope.Payload, &interaction) != nil || interaction.ID == "" {
			return false
		}
		model.snapshot.Interaction = &interaction
		return true
	case kernelevent.EventInteractionClosed:
		model.snapshot.Interaction = nil
		return true
	default:
		return false
	}
}

func upsertLiveMessage(messages []protocol.Message, message protocol.Message) []protocol.Message {
	index := liveMessageIndex(messages, message.ID)
	if index < 0 {
		return append(messages, message)
	}
	messages[index] = message
	return messages
}

func liveMessageIndex(messages []protocol.Message, id string) int {
	for index := range messages {
		if messages[index].ID == id {
			return index
		}
	}
	return -1
}

func liveWorkItemIndex(items []protocol.WorkItem, id string) int {
	for index := range items {
		if items[index].ID == id {
			return index
		}
	}
	return -1
}

func livePlanNodeIndex(nodes []protocol.PlanNode, id string) int {
	for index := range nodes {
		if nodes[index].ID == id {
			return index
		}
	}
	return -1
}
