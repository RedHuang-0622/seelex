package hub

import (
	"context"
	"encoding/json"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// BusyRestoreReport is the durable busy-fact rebuild readout exposed by the
// session residency unit and consumed by the board read surface.
type BusyRestoreReport struct {
	Ran       bool      `json:"ran"`
	Journal   bool      `json:"journal"`
	Sessions  int       `json:"sessions"`
	Approvals int       `json:"approvals"`
	Jobs      int       `json:"jobs"`
	Prompts   int       `json:"prompts"`
	Failures  []string  `json:"failures,omitempty"`
	At        time.Time `json:"at"`
}

// Clone deep-copies a busy rebuild report.
func (r BusyRestoreReport) Clone() BusyRestoreReport {
	clone := r
	clone.Failures = append([]string(nil), r.Failures...)
	return clone
}

// SessionResidency is the board-side session residency port consumed by
// transport. Concrete state belongs to sessionunit.
type SessionResidency interface {
	NoteTurnEvent(sessionID, kind string, payload json.RawMessage)
	SetDeclared(sessionID string, reasons []string)
	NoteApproval(sessionID, decisionID string, open bool)
	NoteJob(sessionID, handle string, running bool)
	NoteJobEvent(sessionID, kind string, payload json.RawMessage)
	DurableKeys(sessionID string, reason contracthub.BusyReason) []string
	NoteSubsession(sessionID string, spawned bool)
	NoteSubsessionIdentified(sessionID, subID string, spawned bool)
	Clear(sessionID string)
	Reasons(sessionID string, entry contracthub.SessionEntry) []contracthub.BusyReason
	// ApprovalCount 是会话当前**未结案**审批数（运行期记账 ∪ 盘上重建身份）。
	// 它只服务读面计数（`session.list` / `board.state` 的 approval_count），
	// 不参与淘汰判定（判定只看"有没有"，见 Reasons）。
	ApprovalCount(sessionID string) int
	NotePrompt(sessionID, decisionID string, view *contracthub.InteractionView)
	ClearPrompt(sessionID, decisionID string)
	PendingPrompt(sessionID string) *contracthub.InteractionView
	Prompt(sessionID, decisionID string) *contracthub.InteractionView
	Report() BusyRestoreReport
	Restore(ctx context.Context)
	LRUCandidates(ctx context.Context, liveSessionIDs []string, attached map[string]bool) []LRUCandidate
	EvictionState(ctx context.Context, sessionID string) (contracthub.SessionEntry, []contracthub.BusyReason, error)
	MarkDormant(ctx context.Context, sessionID string)
}

// SessionStatusLedger 是**展示状态事实账本**在板侧的窄端口（唯一 owner = hub）。
//
// 实现只有一份：`store/sessionstatus.Table`（机制），由组合根 `boot/hubapp` 装配；
// 端口由消费方（hub 传输层）声明。**唯一写者**：只有 hub 的 host 事件/删除路径调用
// NoteChat / MarkViewed / Forget / Flush；sessiond 只上报观察（`session.status`）。
//
// 方法语义逐字沿用账本：
//   - NoteChat 报告一次聊天态观察，返回账本是否因此改变（转换判据在实现里）；
//   - MarkViewed 清未读，**不清** failureKind；
//   - Forget 删除一格（会话被删）；
//   - Flush 串行落盘（失败保留待落表，下次重试）；
//   - Facts 读一格：未读、失败分类、是否存在；
//   - Running 读运行期事实（用于判定"这次观察是否改变了运行态"）；
//   - ResetRunning 在宿主换代（host.register）时清掉上一任宿主的运行期事实：
//     running 不落盘、也不跨宿主代存活，否则新宿主第一次观察到空闲会被误判成
//     "跑完了"（假绿点）。
type SessionStatusLedger interface {
	NoteChat(sessionID string, running, active bool, failureKind string) bool
	MarkViewed(sessionID string) bool
	Forget(sessionID string) bool
	Flush() error
	Facts(sessionID string) (unread bool, failureKind string, ok bool)
	Running(sessionID string) bool
	ResetRunning(sessionID string)
}

// BoardPresence is the board-side observability projection consumed by
// transport. Concrete state belongs to boardunit.
type BoardPresence interface {
	NoteHostBound(lease contracthub.Lease, now time.Time)
	NoteHostPhase(sessionID, phase string, pid int)
	NoteHostDrained(upid contracthub.UPID)
	ForgetHost(sessionID string)
	HostEntries() []contracthub.HostEntry
	AttachFrontend(observation contracthub.Observation, pid int, buildID string, now time.Time)
	AckFrontend(observerID string, cursors map[string]uint64)
	ForgetFrontend(observerID string)
	FrontendEntries() []contracthub.FrontendEntry
}

// SubagentProjection owns the idempotent merge and list projection for the
// board-side subagent summary rows.
type SubagentProjection interface {
	List([]contracthub.SubsessionSummary) []contracthub.SubsessionSummary
	Merge(contracthub.SubsessionSummary, contracthub.SubsessionProgress) (contracthub.SubsessionSummary, bool, bool)
}
