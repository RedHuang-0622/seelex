package hub

import (
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

type QueueReorderParams struct {
	SessionID string `json:"session_id"`
	From      int    `json:"from"`
	To        int    `json:"to"`
}

func (p QueueReorderParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: queue.reorder requires session_id")
	}
	if p.From < 0 || p.To < 0 {
		return fmt.Errorf("hub: queue.reorder indexes must be non-negative")
	}
	return nil
}

type QueueReorderResult struct{}

type QueueRecallParams struct {
	SessionID string `json:"session_id"`
	Index     int    `json:"index"`
}

func (p QueueRecallParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: queue.recall requires session_id")
	}
	if p.Index < 0 {
		return fmt.Errorf("hub: queue.recall index must be non-negative")
	}
	return nil
}

type QueueRecallResult struct {
	Text string `json:"text"`
}

type MessageEditParams struct {
	SessionID string                              `json:"session_id"`
	Request   protocol.EditUserMessageForkRequest `json:"request"`
	// PrepareOnly is internal host-routing state. The hub sets it while asking
	// the parent sessiond to resolve/validate the edit and return a fork plan;
	// the hub then owns the cross-session child write and child-host handoff.
	PrepareOnly bool `json:"prepare_only,omitempty"`
}

func (p MessageEditParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: session.edit_and_fork requires session_id")
	}
	if p.Request.TargetEventSeq == 0 || strings.TrimSpace(p.Request.NewText) == "" ||
		strings.TrimSpace(p.Request.OperationID) == "" {
		return fmt.Errorf("hub: session.edit_and_fork requires target_event_seq, new_text and operation_id")
	}
	return nil
}

type HistorySearchParams struct {
	SessionID string `json:"session_id"`
	Query     string `json:"query"`
	Limit     int    `json:"limit,omitempty"`
}

func (p HistorySearchParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" || strings.TrimSpace(p.Query) == "" {
		return fmt.Errorf("hub: history.search requires session_id and query")
	}
	if p.Limit < 0 {
		return fmt.Errorf("hub: history.search limit must be non-negative")
	}
	return nil
}

type ConversationViewParams struct {
	Ref     dto.ConversationSessionRef  `json:"ref"`
	Request dto.ConversationViewRequest `json:"request,omitempty"`
}

type ConversationChatParams struct {
	Ref     dto.ConversationSessionRef  `json:"ref"`
	Request dto.ConversationChatRequest `json:"request"`
}

type ConversationRecoverParams struct {
	Ref dto.ConversationSessionRef `json:"ref"`
}

// ConversationRouteSessionID selects the sessiond that owns the conversation
// window. Main/subagent use their own ID when no parent is supplied; teammate
// and nested windows route through MainSessionID.
func ConversationRouteSessionID(ref dto.ConversationSessionRef) (string, error) {
	if strings.TrimSpace(string(ref.Kind)) == "" {
		return "", fmt.Errorf("hub: conversation kind is required")
	}
	if strings.TrimSpace(ref.SessionID) == "" {
		return "", fmt.Errorf("hub: conversation session_id is required")
	}
	switch ref.Kind {
	case dto.ConversationMain:
		return strings.TrimSpace(ref.SessionID), nil
	case dto.ConversationSubagent, dto.ConversationTeammate:
		if main := strings.TrimSpace(ref.MainSessionID); main != "" {
			return main, nil
		}
		return strings.TrimSpace(ref.SessionID), nil
	default:
		return "", fmt.Errorf("hub: unknown conversation kind %q", ref.Kind)
	}
}

func (p ConversationViewParams) Validate() error {
	_, err := ConversationRouteSessionID(p.Ref)
	return err
}

func (p ConversationChatParams) Validate() error {
	if strings.TrimSpace(p.Request.Message) == "" {
		return fmt.Errorf("hub: conversation.chat requires a message")
	}
	_, err := ConversationRouteSessionID(p.Ref)
	return err
}

func (p ConversationRecoverParams) Validate() error {
	_, err := ConversationRouteSessionID(p.Ref)
	return err
}
