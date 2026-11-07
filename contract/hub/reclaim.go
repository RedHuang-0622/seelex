package hub

import (
	"fmt"
	"strings"
)

// HostSubsessionReclaimParams asks the hub to reclaim one teammate/subsession
// after a team owner has already stopped its jobs. The hub validates ownership
// against the persisted team plan and bindings; the sessiond never writes a
// sibling session directly.
type HostSubsessionReclaimParams struct {
	MainSessionID string `json:"main_session_id"`
	SessionID     string `json:"session_id"`
	Reason        string `json:"reason,omitempty"`
}

// Validate checks the request identity only. Ownership is a hub-side fact and
// deliberately is not trusted from the caller.
func (p HostSubsessionReclaimParams) Validate() error {
	if strings.TrimSpace(p.MainSessionID) == "" {
		return fmt.Errorf("host.subsession.reclaim: main_session_id is required")
	}
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("host.subsession.reclaim: session_id is required")
	}
	if strings.TrimSpace(p.MainSessionID) == strings.TrimSpace(p.SessionID) {
		return fmt.Errorf("host.subsession.reclaim: the main session cannot reclaim itself")
	}
	return nil
}

// HostSubsessionReclaimResult is idempotent: Reclaimed may already be true
// when the target session was removed by an earlier close attempt.
type HostSubsessionReclaimResult struct {
	SessionID string `json:"session_id"`
	Reclaimed bool   `json:"reclaimed"`
}
