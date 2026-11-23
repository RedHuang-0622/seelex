package host

import (
	"context"
	"errors"

	"github.com/RedHuang-0622/seelex/application/workstream"
	"github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// WorkstreamExecutorAdapter bridges application/workstream.Executor to the
// backend assemble.Runtime mandatory cross-process subagent dispatcher.
type WorkstreamExecutorAdapter struct {
	Runtime *assemble.Runtime
}

var _ workstream.Executor = (*WorkstreamExecutorAdapter)(nil)

// ExecuteSubagent delegates a single subagent dispatch item to Runtime.
func (a *WorkstreamExecutorAdapter) ExecuteSubagent(ctx context.Context, item dto.SubagentDispatchItem) (string, error) {
	if a == nil || a.Runtime == nil {
		return "", errors.New("host: runtime is not configured for workstream dispatch")
	}
	return a.Runtime.DispatchSubagentUnit(ctx, item)
}

// WorkstreamJobLedgerAdapter bridges application/workstream.JobLedger to the
// backend assemble.Runtime subagent job ledger.
type WorkstreamJobLedgerAdapter struct {
	Runtime *assemble.Runtime
}

var _ workstream.JobLedger = (*WorkstreamJobLedgerAdapter)(nil)

func (a *WorkstreamJobLedgerAdapter) Register(sessionID, id, goal string, cancel context.CancelFunc) (string, error) {
	if a == nil || a.Runtime == nil {
		return "", errors.New("host: runtime is not configured for workstream job ledger")
	}
	return a.Runtime.RegisterSubagentJob(sessionID, id, goal, cancel)
}

func (a *WorkstreamJobLedgerAdapter) Note(handle, text string) {
	if a != nil && a.Runtime != nil {
		a.Runtime.NoteSubagentJob(handle, text)
	}
}

func (a *WorkstreamJobLedgerAdapter) Complete(handle string, state dto.AsyncState) {
	if a != nil && a.Runtime != nil {
		a.Runtime.CompleteSubagentJob(handle, state)
	}
}
