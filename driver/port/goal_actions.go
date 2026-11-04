package port

import "context"

// GoalActions is the explicit-session shape used by split frontends. The
// session ID comes from the frontend's local view, not from the board.
type GoalActions interface {
	GoalPauseFor(ctx context.Context, sessionID string) error
	GoalContinueFor(ctx context.Context, sessionID string) error
}
