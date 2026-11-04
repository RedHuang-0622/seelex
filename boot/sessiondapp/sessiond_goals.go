package sessiondapp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/application/assembly"
	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type sessionGoalController interface {
	GoalPauseFor(context.Context, string) error
	GoalContinueFor(context.Context, string) error
}

// SessionGoalInvocations registers the pull-channel goal writes on the host.
func SessionGoalInvocations(sessionAssembly *SessionAssembly) map[string]InvokeHandler {
	if sessionAssembly == nil || sessionAssembly.Application == nil {
		return nil
	}
	components := assembly.ComponentsFor(sessionAssembly.Application)
	goalApp := components.Admin.Goal
	if goalApp == nil {
		return nil
	}
	return newSessionGoalInvocations(goalApp)
}

func newSessionGoalInvocations(goalApp sessionGoalController) map[string]InvokeHandler {
	handle := func(action string, run func(context.Context, string) error) InvokeHandler {
		return func(ctx context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.GoalControlParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, fmt.Errorf("goal %s params: %w", action, err)
			}
			params.SessionID = strings.TrimSpace(params.SessionID)
			if err := params.Validate(); err != nil {
				return nil, err
			}
			if err := run(ctx, params.SessionID); err != nil {
				return nil, err
			}
			return contracthub.GoalControlResult{
				SessionID: params.SessionID,
				Action:    action,
				Accepted:  true,
			}, nil
		}
	}
	return map[string]InvokeHandler{
		apphub.UnitMethodGoalPause: handle("pause", func(ctx context.Context, sessionID string) error {
			return goalApp.GoalPauseFor(ctx, sessionID)
		}),
		apphub.UnitMethodGoalContinue: handle("continue", func(ctx context.Context, sessionID string) error {
			return goalApp.GoalContinueFor(ctx, sessionID)
		}),
	}
}
