package hub

import (
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

const (
	UnitMethodToolRecordBoard     = "tool_record.board"
	UnitMethodReferenceResult     = "reference.tool_result"
	UnitMethodRoleSessionRead     = "role_session.read"
	UnitMethodAccountList         = "account.list"
	UnitMethodAccountSelect       = "account.select"
	UnitMethodAccountBalance      = "account.balance"
	UnitMethodWorkspaceRead       = "workspace.read"
	UnitMethodQueueReorder        = "queue.reorder"
	UnitMethodQueueRecall         = "queue.recall"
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
	UnitMethodWorkItemBoard       = "work_item.board"
	UnitMethodWorkItemWrite       = "work_item.write"
	UnitMethodScheduleList        = "schedule.list"
	UnitMethodScheduleEdit        = "schedule.edit"
	UnitMethodAccountDetails      = "account.details"
	UnitMethodAccountUpsert       = "account.upsert"
	UnitMethodAccountDelete       = "account.delete"
	UnitMethodAccountWindow       = "account.window"
	UnitMethodSSHUserSpaces       = "ssh.user_spaces"
	UnitMethodSSHSet              = "ssh.set"
	UnitMethodSessionFork         = "session.fork"
	UnitMethodSessionDelete       = "session.delete"
	UnitMethodSessionArchive      = "session.archive"
	UnitMethodSessionMeta         = "session.meta"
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
