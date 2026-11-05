package hubclient

import (
	"context"
	"fmt"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// SessionActivityFor reads the board's authoritative turn activity projection.
func (c *Client) SessionActivityFor(ctx context.Context, sessionID string) (port.SessionActivityState, error) {
	reply, err := c.call(ctx, contracthub.MethodBoardState, struct{}{})
	if err != nil {
		return port.SessionActivityState{}, err
	}
	var result struct {
		Sessions []contracthub.SessionEntry `json:"sessions"`
	}
	if err := reply.DecodeResult(&result); err != nil {
		return port.SessionActivityState{}, fmt.Errorf("board.state 回执无法解析: %w", err)
	}
	for _, entry := range result.Sessions {
		if entry.SessionID != sessionID {
			continue
		}
		state := port.SessionActivityState{LastSeq: entry.LastSeq}
		for _, reason := range entry.BusyReasons {
			if reason == contracthub.BusyReasonTurnActive {
				state.TurnActive = true
				break
			}
		}
		return state, nil
	}
	return port.SessionActivityState{}, fmt.Errorf("board.state has no session %q", sessionID)
}
