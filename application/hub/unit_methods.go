package hub

import (
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

const (
	UnitMethodToolRecordBoard = "tool_record.board"
	UnitMethodReferenceResult = "reference.tool_result"
	UnitMethodRoleSessionRead = "role_session.read"
	UnitMethodAccountList     = "account.list"
	UnitMethodAccountSelect   = "account.select"
	UnitMethodAccountBalance  = "account.balance"
	UnitMethodWorkspaceRead   = "workspace.read"
	UnitMethodQueueReorder    = "queue.reorder"
	UnitMethodQueueRecall     = "queue.recall"
	// UnitMethodQueueCommit 是就绪队列整批提交的单元方法（与协议方法名逐字相同，
	// 与 queue.* 同一惯例）：板经 host.invoke 隧道把整批交给活宿主。
	UnitMethodQueueCommit         = "queue.commit"
	UnitMethodMessageEdit         = "session.edit_and_fork"
	UnitMethodHistorySearch       = "history.search"
	UnitMethodConversationView    = "conversation.view"
	UnitMethodConversationChat    = "conversation.chat"
	UnitMethodConversationRecover = "conversation.recover"
	UnitMethodPolicyRead          = "policy.read"
	UnitMethodPolicyWrite         = "policy.write"
	UnitMethodWorkspaceWrite      = "workspace.write"
	UnitMethodMediaAttach         = "media.attach"
	UnitMethodMediaResolve        = "media.resolve"
	UnitMethodMediaRead           = "media.read"
	// 文档附件的三格（v31）：与图片共用分片机制，但 DTO、上限与落盘种类独立。
	// 单元方法名与协议方法名逐字相同（与 media.* 同一惯例）。
	UnitMethodMediaAttachDocument  = "media.attach_document"
	UnitMethodMediaResolveDocument = "media.resolve_document"
	UnitMethodMediaReadDocument    = "media.read_document"
	UnitMethodWorkItemBoard        = "work_item.board"
	UnitMethodWorkItemWrite        = "work_item.write"
	UnitMethodScheduleList         = "schedule.list"
	UnitMethodScheduleEdit         = "schedule.edit"
	UnitMethodAccountDetails       = "account.details"
	UnitMethodAccountUpsert        = "account.upsert"
	UnitMethodAccountDelete        = "account.delete"
	UnitMethodAccountWindow        = "account.window"
	UnitMethodSessionFork          = "session.fork"
	UnitMethodSessionDelete        = "session.delete"
	UnitMethodSessionArchive       = "session.archive"
	UnitMethodSessionMeta          = "session.meta"
	// UnitMethodPromptOptimize 是提示词优化的单元方法（v30 M4/D11）：板经
	// host.invoke 隧道把 dto.PromptOptimizeRequest 交给活宿主，宿主侧
	// application/promptopt（QuickChat 承载）改写后回 dto.PromptOptimizeResult。
	UnitMethodPromptOptimize = "prompt.optimize"
)

type ToolRecordParams = contracthub.ToolRecordParams
type ToolRecordResult = contracthub.ToolRecordResult
type ReferenceToolResultParams = contracthub.ReferenceToolResultParams
type ReferenceToolResult = protocol.ToolResultPage
type RoleSessionReadParams = contracthub.RoleSessionReadParams
type RoleSessionReadResult = dto.RoleSnapshot

type AccountRouteParams = contracthub.AccountRouteParams
type AccountRefParams = contracthub.AccountRefParams
type AccountListResult = contracthub.AccountListResult
type AccountSelectResult = contracthub.AccountSelectResult

type WorkspaceReadParams = contracthub.WorkspaceReadParams
type WorkspaceReadResult = contracthub.WorkspaceReadResult

type PromptOptimizeParams = contracthub.PromptOptimizeParams
type PromptOptimizeResult = contracthub.PromptOptimizeResult

type QueueReorderParams = contracthub.QueueReorderParams
type QueueReorderResult = contracthub.QueueReorderResult
type QueueRecallParams = contracthub.QueueRecallParams
type QueueRecallResult = contracthub.QueueRecallResult
type MessageEditParams = contracthub.MessageEditParams
type HistorySearchParams = contracthub.HistorySearchParams
type ConversationViewParams = contracthub.ConversationViewParams
type ConversationChatParams = contracthub.ConversationChatParams
type ConversationRecoverParams = contracthub.ConversationRecoverParams
type PolicyParams = contracthub.PolicyParams
type PolicyResult = contracthub.PolicyResult
