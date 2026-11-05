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

// RecoveryPlan is the canonical interrupted-turn append plan for a takeover.
type RecoveryPlan struct {
	Events      []contracthub.HostEvent
	Interrupted []string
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
	NotePrompt(sessionID, decisionID string, view *contracthub.InteractionView)
	ClearPrompt(sessionID, decisionID string)
	PendingPrompt(sessionID string) *contracthub.InteractionView
	Prompt(sessionID, decisionID string) *contracthub.InteractionView
	Report() BusyRestoreReport
	Restore(ctx context.Context)
	AppendFact(ctx context.Context, sessionID, kind string, payload any) bool
	EmitApprovalFact(ctx context.Context, sessionID, kind string, payload any) bool
	PlanTakeoverRecovery(
		events []contracthub.JournalEvent,
		previous contracthub.Lease,
		granted contracthub.Lease,
		now time.Time,
	) (RecoveryPlan, error)
	LRUCandidates(ctx context.Context, liveSessionIDs []string, attached map[string]bool) []LRUCandidate
	EvictionState(ctx context.Context, sessionID string) (contracthub.SessionEntry, []contracthub.BusyReason, error)
	MarkDormant(ctx context.Context, sessionID string)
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
