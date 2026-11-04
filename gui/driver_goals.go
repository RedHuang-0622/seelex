package gui

import (
	"context"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/driver/port"
)

type driverGoals struct {
	view    *DriverView
	actions port.GoalActions
}

var _ port.Goals = (*driverGoals)(nil)

func (g *driverGoals) GoalPause(ctx context.Context) error {
	return g.run(ctx, true)
}

func (g *driverGoals) GoalContinue(ctx context.Context) error {
	return g.run(ctx, false)
}

func (g *driverGoals) run(ctx context.Context, pause bool) error {
	if g == nil || g.actions == nil {
		return fmt.Errorf("GUI 目标面板：GoalActions 未装配")
	}
	sessionID := strings.TrimSpace(g.view.SessionID())
	if sessionID == "" {
		return fmt.Errorf("GUI 目标面板：当前没有选中会话")
	}
	if pause {
		return g.actions.GoalPauseFor(ctx, sessionID)
	}
	return g.actions.GoalContinueFor(ctx, sessionID)
}
