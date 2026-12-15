package dto

import (
	"encoding/json"
	"strings"
	"time"
)

// ConversationKind identifies the fixed conversation window exposed by each
// agent layer. M1 unifies execution units under ConversationSubagent; bound
// WorkItem sessions are distinguished by ConversationSessionRef.Bound.
type ConversationKind string

const (
	ConversationMain     ConversationKind = "main"
	ConversationSubagent ConversationKind = "subagent"
	// Deprecated: legacy decode-only compatibility constant; removed in M8.
	// New code and wire payloads must emit ConversationSubagent with Bound=true.
	ConversationTeammate ConversationKind = "teammate"
)

// DecodeConversationKind decodes a wire/persisted conversation kind into the
// canonical (ConversationKind, bound) pair. Legacy "teammate" normalizes to
// (ConversationSubagent, true).
func DecodeConversationKind(raw string) (ConversationKind, bool, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(ConversationMain):
		return ConversationMain, false, true
	case string(ConversationSubagent):
		return ConversationSubagent, false, true
	case string(ConversationTeammate):
		return ConversationSubagent, true, true
	default:
		return "", false, false
	}
}

// NormalizeConversationRef returns ref with legacy ConversationTeammate
// normalized to ConversationSubagent + Bound=true.
func NormalizeConversationRef(ref ConversationSessionRef) ConversationSessionRef {
	if kind, bound, ok := DecodeConversationKind(string(ref.Kind)); ok {
		ref.Kind = kind
		if bound {
			ref.Bound = true
		}
	}
	return ref
}

// ConversationSessionRef identifies one conversation window. Main uses the
// main SessionID; ephemeral subagent uses its own SessionID; bound subagent
// carries Bound=true together with WorkItemID and that WorkItem's SessionID.
type ConversationSessionRef struct {
	Kind          ConversationKind `json:"kind"`
	Bound         bool             `json:"bound,omitempty"`
	SessionID     string           `json:"session_id"`
	MainSessionID string           `json:"main_session_id,omitempty"`
	TeamID        string           `json:"team_id,omitempty"`
	Role          string           `json:"role,omitempty"`
	WorkItemID    string           `json:"work_item_id,omitempty"`
}

// UnmarshalJSON decodes ConversationSessionRef and normalizes legacy
// `"kind": "teammate"` into ConversationSubagent + Bound=true.
func (r *ConversationSessionRef) UnmarshalJSON(data []byte) error {
	type alias ConversationSessionRef
	var raw alias
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*r = NormalizeConversationRef(ConversationSessionRef(raw))
	return nil
}

// MarshalJSON normalizes ConversationSessionRef before encoding so wire output
// never emits the retired "teammate" kind.
func (r ConversationSessionRef) MarshalJSON() ([]byte, error) {
	type alias ConversationSessionRef
	return json.Marshal(alias(NormalizeConversationRef(r)))
}

// ConversationRecordKind is the complete execution-record vocabulary. A
// provider assistant row with reasoning is split into assistant and reasoning
// records so clipping and pagination remain uniform.
type ConversationRecordKind string

const (
	ConversationRecordSystem       ConversationRecordKind = "system"
	ConversationRecordUser         ConversationRecordKind = "user"
	ConversationRecordAssistant    ConversationRecordKind = "assistant"
	ConversationRecordReasoning    ConversationRecordKind = "reasoning"
	ConversationRecordToolCall     ConversationRecordKind = "tool_call"
	ConversationRecordToolResult   ConversationRecordKind = "tool_result"
	ConversationRecordStage        ConversationRecordKind = "stage"
	ConversationRecordRecoveryNote ConversationRecordKind = "recovery_note"
)

// ConversationRecord is one independently displayable execution record.
type ConversationRecord struct {
	ID         string                 `json:"id,omitempty"`
	Kind       ConversationRecordKind `json:"kind"`
	Role       string                 `json:"role,omitempty"`
	Content    string                 `json:"content,omitempty"`
	Reasoning  string                 `json:"reasoning_content,omitempty"`
	ToolName   string                 `json:"tool_name,omitempty"`
	ToolCallID string                 `json:"tool_call_id,omitempty"`
	// 注意：本结构刻意**不带**工具分类字段（历史上的 ToolKind 已退役，2026-11-11）。
	// 分类判据唯一在权限路由组表（backend/limit/policy.RoutePermissionGroup），
	// 前端按 ToolName 查 runtime 快照的 tool_permission_groups 目录取权限组。
	// 旧落盘行里的 "tool_kind" 键由 JSON 反序列化自然忽略。
	Status    string    `json:"status,omitempty"`
	Error     string    `json:"error,omitempty"`
	At        time.Time `json:"at,omitempty"`
	Truncated bool      `json:"truncated,omitempty"`
}

// ConversationViewRequest is shared by all three adapters. Limit<=0 uses the
// adapter's default; Kinds empty means all record kinds.
type ConversationViewRequest struct {
	Offset   int                      `json:"offset,omitempty"`
	Limit    int                      `json:"limit,omitempty"`
	MaxRunes int                      `json:"max_runes,omitempty"`
	Kinds    []ConversationRecordKind `json:"kinds,omitempty"`
}

// SessionRecordPage is the only paginated execution-history payload used by
// generic conversation views, team_message reads, and WorkItem execution.
type SessionRecordPage struct {
	SessionID string               `json:"session_id,omitempty"`
	Status    string               `json:"status,omitempty"`
	Recovery  SessionRecoveryState `json:"recovery,omitempty"`
	Records   []ConversationRecord `json:"records"`
	Offset    int                  `json:"offset"`
	Limit     int                  `json:"limit"`
	Total     int                  `json:"total"`
	HasMore   bool                 `json:"has_more"`
	Truncated bool                 `json:"truncated"`
}

// SessionRecoveryState is the shared live -> cold -> interrupted -> missing
// recovery vocabulary, plus "unobserved"（2026-12-11 补的一态）。
//
// "unobserved" 这一格把「看不到」与「已停」分开：**记录说在跑、但本进程没有它的内容通道**，
// 且没有任何"已停"证据。旧词表只有 interrupted，于是跨进程派发的子代理（父进程从不
// 注册它的会话）被折成"已中断"——把正在跑的事误报成已停。判据唯一一份在
// `backend/multiagent/subagent/liveness.go`（`ResolveLiveness`），本包只负责把
// 结论摆上 wire，不在这里另写一份折法。
type SessionRecoveryState string

const (
	RecoveryLive        SessionRecoveryState = "live"
	RecoveryCold        SessionRecoveryState = "cold"
	RecoveryInterrupted SessionRecoveryState = "interrupted"
	RecoveryMissing     SessionRecoveryState = "missing"
	// RecoveryUnobserved：记录说在跑，但本进程没有它的内容通道，且没有"已停"证据。
	// 展示口径是「在跑，内容不在本进程」，不是"已中断"。
	RecoveryUnobserved SessionRecoveryState = "unobserved"
)

// SessionRecovery describes how the conversation window was resolved.
type SessionRecovery struct {
	State       SessionRecoveryState `json:"state"`
	SessionID   string               `json:"session_id,omitempty"`
	Durable     bool                 `json:"durable"`
	ResumeNote  string               `json:"resume_note,omitempty"`
	RecoveredAt time.Time            `json:"recovered_at,omitempty"`
}

// ConversationChatRequest is one user turn. WaitMS<=0 uses the adapter default.
//
// DocumentRefs / ImageRefs 是输入框里挂着的文档、图片附件 ref（`media.attach_document`
// / `media.attach` 落盘后返回的 Ref）。只传 ref，不传字节：字节留在目标会话的媒体
// 分区里，由目标宿主按 ref 解析展示元数据；任一 ref 解析不出来整条提交显式失败。
// 字段可空——旧的纯文本提交不带这两个键，wire 形状逐字不变。图片字节仍走既有随图
// 通道，ImageRefs 只补给用户消息行缺失的展示元数据。
type ConversationChatRequest struct {
	Message      string   `json:"message"`
	WaitMS       int      `json:"wait_ms,omitempty"`
	ClientMsgID  string   `json:"client_msg_id,omitempty"`
	DocumentRefs []string `json:"document_refs,omitempty"`
	ImageRefs    []string `json:"image_refs,omitempty"`
}

// ChatReceipt is the bounded chat result. When TimedOut is true, JobHandle is
// the durable in-process handle for fetching the eventual reply.
type ChatReceipt struct {
	Accepted    bool                 `json:"accepted"`
	SessionID   string               `json:"session_id,omitempty"`
	ClientMsgID string               `json:"client_msg_id,omitempty"`
	TurnID      string               `json:"turn_id,omitempty"`
	Queued      bool                 `json:"queued,omitempty"`
	QueueIndex  int                  `json:"queue_index"`
	JobHandle   string               `json:"job_handle,omitempty"`
	Reply       string               `json:"reply,omitempty"`
	TimedOut    bool                 `json:"timed_out,omitempty"`
	State       SessionRecoveryState `json:"state,omitempty"`
}
