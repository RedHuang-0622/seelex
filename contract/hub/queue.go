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

// QueueCommitParams 是就绪队列**整批提交**的入参（编辑队列 → 就绪队列）。
//
// 整批保序提交是就绪队列的**唯一入口**：条目一旦入队就只读（append-only），
// 不再有排序与撤回——那两件事属于前端那一段（编辑队列）。
type QueueCommitParams struct {
	SessionID string                     `json:"session_id"`
	Items     []protocol.QueueCommitItem `json:"items"`
}

// Validate 钉住整批提交的四条入参判据：会话非空、批次非空、每条 client_msg_id 与
// 正文非空、同一批内 client_msg_id 唯一（它是幂等键，重复会让同一条消息入队两次）。
func (p QueueCommitParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: queue.commit requires session_id")
	}
	if len(p.Items) == 0 {
		return fmt.Errorf("hub: queue.commit requires items")
	}
	seen := make(map[string]struct{}, len(p.Items))
	for index, item := range p.Items {
		clientMsgID := strings.TrimSpace(item.ClientMsgID)
		if clientMsgID == "" {
			return fmt.Errorf("hub: queue.commit item %d requires client_msg_id", index)
		}
		if strings.TrimSpace(item.Content) == "" {
			return fmt.Errorf("hub: queue.commit item %d requires content", index)
		}
		if _, duplicated := seen[clientMsgID]; duplicated {
			return fmt.Errorf("hub: queue.commit item %d duplicates client_msg_id %q", index, clientMsgID)
		}
		seen[clientMsgID] = struct{}{}
	}
	return nil
}

// QueueCommitResult 是 queue.commit 的回执。
type QueueCommitResult struct {
	// Receipt 是这次整批提交的权威回执（是否接受 / 实际入队条数 / 幂等跳过条数 /
	// 会话 id）。回执形状与协议层同源（`protocol.QueueCommitReceipt`），不另写一份。
	Receipt protocol.QueueCommitReceipt `json:"receipt"`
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
