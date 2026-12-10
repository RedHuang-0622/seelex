package contract

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// DispatchPort is the single application-level port for dispatching one or more
// subagents (ephemeral ad-hoc or Goal/Plan-bound). Tools such as subagents_dispatch
// and subagent_dispatch route through this port rather than running their own
// independent execution loops.
type DispatchPort interface {
	Dispatch(ctx context.Context, req dto.SubagentDispatchRequest) (dto.SubagentDispatchReceipt, error)
	CancelBatch(ctx context.Context, batchID string) error
}
