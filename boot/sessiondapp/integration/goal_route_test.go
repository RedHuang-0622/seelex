package integration

import (
	"context"
	"encoding/json"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	. "github.com/RedHuang-0622/seelex/boot/sessiondapp"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestGoalRouteReachesRegisteredHost(t *testing.T) {
	rig := newIdentityRig(t)
	const sessionID = "s-goal-e2e"
	rig.createSession(sessionID)

	var got []string
	host, err := RunHost(HostOptions{
		PipePath: rig.pipePath, StateDir: rig.stateDir, SessionID: sessionID,
		Turn: identityNoopTurn{}, Out: &syncBuffer{}, ErrOut: &syncBuffer{},
		Invocations: map[string]InvokeHandler{
			apphub.UnitMethodGoalPause: func(_ context.Context, raw json.RawMessage) (any, error) {
				var params contracthub.GoalControlParams
				if err := json.Unmarshal(raw, &params); err != nil {
					return nil, err
				}
				got = append(got, "pause:"+params.SessionID)
				return contracthub.GoalControlResult{SessionID: params.SessionID, Action: "pause", Accepted: true}, nil
			},
			apphub.UnitMethodGoalContinue: func(_ context.Context, raw json.RawMessage) (any, error) {
				var params contracthub.GoalControlParams
				if err := json.Unmarshal(raw, &params); err != nil {
					return nil, err
				}
				got = append(got, "continue:"+params.SessionID)
				return contracthub.GoalControlResult{SessionID: params.SessionID, Action: "continue", Accepted: true}, nil
			},
		},
	})
	if err != nil {
		t.Fatalf("RunHost: %v", err)
	}
	served := make(chan error, 1)
	go func() { served <- host.Serve() }()
	t.Cleanup(func() {
		_ = host.Shutdown("goal route cleanup")
		<-served
	})

	var result contracthub.GoalControlResult
	rig.client.ok(contracthub.MethodGoalPause, contracthub.GoalControlParams{SessionID: sessionID}, &result)
	if !result.Accepted || result.Action != "pause" || len(got) != 1 || got[0] != "pause:"+sessionID {
		t.Fatalf("pause route result=%+v host=%v", result, got)
	}
	rig.client.ok(contracthub.MethodGoalContinue, contracthub.GoalControlParams{SessionID: sessionID}, &result)
	if result.Action != "continue" || len(got) != 2 || got[1] != "continue:"+sessionID {
		t.Fatalf("continue route result=%+v host=%v", result, got)
	}
}
