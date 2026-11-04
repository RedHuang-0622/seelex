package hubclient

import (
	"context"
	"fmt"
	"strings"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

var _ interface {
	GoalPauseFor(context.Context, string) error
	GoalContinueFor(context.Context, string) error
} = (*Client)(nil)

func (c *Client) GoalPauseFor(ctx context.Context, sessionID string) error {
	return c.goalControl(ctx, contracthub.MethodGoalPause, sessionID)
}

func (c *Client) GoalContinueFor(ctx context.Context, sessionID string) error {
	return c.goalControl(ctx, contracthub.MethodGoalContinue, sessionID)
}

func (c *Client) goalControl(ctx context.Context, method, sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return fmt.Errorf("hubclient: %s 缺少 session_id", method)
	}
	reply, err := c.call(ctx, method, contracthub.GoalControlParams{SessionID: sessionID})
	if err != nil {
		return err
	}
	var result contracthub.GoalControlResult
	if err := reply.DecodeResult(&result); err != nil {
		return fmt.Errorf("hubclient: %s 回执解码: %w", method, err)
	}
	if !result.Accepted || result.SessionID != sessionID {
		return fmt.Errorf("hubclient: %s 未确认目标写位（session=%q accepted=%v）",
			method, result.SessionID, result.Accepted)
	}
	return nil
}
