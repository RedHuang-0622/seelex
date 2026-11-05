package sessionunit

import (
	"context"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// LRUCandidates folds live session IDs, index activity and busy reasons into
// the pure eviction selector's input.
func (r *Residency) LRUCandidates(ctx context.Context, liveSessionIDs []string, attached map[string]bool) []apphub.LRUCandidate {
	if r == nil || r.opts.Index == nil {
		return nil
	}
	out := make([]apphub.LRUCandidate, 0, len(liveSessionIDs))
	for _, sessionID := range liveSessionIDs {
		entry, err := r.opts.Index.Get(ctx, sessionID)
		if err != nil {
			entry = contracthub.SessionEntry{SessionID: sessionID}
		}
		out = append(out, apphub.LRUCandidate{
			SessionID:    sessionID,
			LastActiveAt: entry.LastActiveAt,
			Busy:         r.Reasons(sessionID, entry),
			Attached:     attached[sessionID],
		})
	}
	return out
}
