package sessionunit

import (
	"context"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// EvictionState reads the row and its current non-evictable reasons.
func (r *Residency) EvictionState(
	ctx context.Context,
	sessionID string,
) (contracthub.SessionEntry, []contracthub.BusyReason, error) {
	if r == nil || r.opts.Index == nil {
		return contracthub.SessionEntry{}, nil, apphub.ErrSessionNotFound
	}
	entry, err := r.opts.Index.Get(ctx, sessionID)
	if err != nil {
		return contracthub.SessionEntry{}, nil, apphub.ErrSessionNotFound
	}
	return entry, r.Reasons(sessionID, entry), nil
}

// MarkDormant converges a row to the dormant state and clears volatile facts.
func (r *Residency) MarkDormant(ctx context.Context, sessionID string) {
	if r == nil || r.opts.Index == nil {
		return
	}
	entry, err := r.opts.Index.Get(ctx, sessionID)
	if err != nil {
		return
	}
	entry.State = contracthub.SessionStateDormant
	entry.UPID = contracthub.UPID{}
	entry.SubsessionCount = 0
	entry.Subsessions = nil
	entry.BusyReasons = nil
	entry.UpdatedAt = r.now().UTC()
	if err := r.opts.Index.Put(ctx, entry); err != nil {
		r.logf("索引用 dormant 收敛失败（session=%s）：%v", sessionID, err)
	}
	r.Clear(sessionID)
}
