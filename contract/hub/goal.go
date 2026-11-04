package hub

import (
	"fmt"
	"strings"
)

// GoalControlParams routes one pull-channel goal action to a session owner.
type GoalControlParams struct {
	SessionID string `json:"session_id"`
}

// Validate requires an explicit session ID.
func (p GoalControlParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: goal control requires session_id")
	}
	return nil
}

// GoalControlResult acknowledges that the host accepted the goal write.
type GoalControlResult struct {
	SessionID string `json:"session_id"`
	Action    string `json:"action"`
	Accepted  bool   `json:"accepted"`
}
