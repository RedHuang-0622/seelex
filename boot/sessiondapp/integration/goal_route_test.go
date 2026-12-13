package integration

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubapp "github.com/RedHuang-0622/seelex/boot"
	. "github.com/RedHuang-0622/seelex/boot/sessiondapp"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type goalNoopTurn struct{}

func (goalNoopTurn) RunTurn(context.Context, string, string, string, func(contracthub.HostEvent)) error {
	return nil
}

func TestGoalRouteReachesRegisteredHost(t *testing.T) {
	dataRoot := t.TempDir()
	stateDir := filepath.Join(dataRoot, "state")
	storePath := filepath.Join(dataRoot, "sessions")
	for _, dir := range []string{stateDir, storePath} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("create %s: %v", dir, err)
		}
	}
	pipePath := testPipePath(t)
	app, err := hubapp.RunHub(hubapp.HubOptions{
		Version:   "goal-route-test",
		Out:       &syncBuffer{},
		StateDir:  stateDir,
		PipePath:  pipePath,
		StorePath: storePath,
		Limits:    apphub.LRULimits{MaxLiveHosts: 4, MaxIdleMinutes: 15},
		BootID:    "boot-goal-route",
	})
	if err != nil {
		t.Fatalf("RunHub: %v", err)
	}
	servedHub := make(chan error, 1)
	go func() { servedHub <- app.Serve() }()
	t.Cleanup(func() {
		_ = app.Shutdown()
		<-servedHub
	})
	client := newLruClient(t, app, stateDir)
	const sessionID = "s-goal-e2e"
	client.ok(contracthub.MethodSessionCreate, map[string]any{"session_id": sessionID}, nil)

	var mu sync.Mutex
	var got []string
	host, err := RunHost(HostOptions{
		PipePath: app.Endpoint().Pipe, StateDir: stateDir, SessionID: sessionID,
		Turn: goalNoopTurn{}, Out: &syncBuffer{}, ErrOut: &syncBuffer{},
		Invocations: map[string]InvokeHandler{
			apphub.UnitMethodGoalPause: func(_ context.Context, raw json.RawMessage) (any, error) {
				var params contracthub.GoalControlParams
				if err := json.Unmarshal(raw, &params); err != nil {
					return nil, err
				}
				mu.Lock()
				got = append(got, "pause:"+params.SessionID)
				mu.Unlock()
				return contracthub.GoalControlResult{SessionID: params.SessionID, Action: "pause", Accepted: true}, nil
			},
			apphub.UnitMethodGoalContinue: func(_ context.Context, raw json.RawMessage) (any, error) {
				var params contracthub.GoalControlParams
				if err := json.Unmarshal(raw, &params); err != nil {
					return nil, err
				}
				mu.Lock()
				got = append(got, "continue:"+params.SessionID)
				mu.Unlock()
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
	client.ok(contracthub.MethodGoalPause, contracthub.GoalControlParams{SessionID: sessionID}, &result)
	mu.Lock()
	pauseLen := len(got)
	var pauseFirst string
	if pauseLen > 0 {
		pauseFirst = got[0]
	}
	mu.Unlock()
	if !result.Accepted || result.Action != "pause" || pauseLen != 1 || pauseFirst != "pause:"+sessionID {
		t.Fatalf("pause route result=%+v host=%v", result, got)
	}
	client.ok(contracthub.MethodGoalContinue, contracthub.GoalControlParams{SessionID: sessionID}, &result)
	mu.Lock()
	contLen := len(got)
	var contSecond string
	if contLen > 1 {
		contSecond = got[1]
	}
	mu.Unlock()
	if result.Action != "continue" || contLen != 2 || contSecond != "continue:"+sessionID {
		t.Fatalf("continue route result=%+v host=%v", result, got)
	}
}
