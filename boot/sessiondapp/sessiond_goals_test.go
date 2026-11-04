package sessiondapp

import (
	"context"
	"encoding/json"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type goalControllerFake struct {
	calls []string
}

func (f *goalControllerFake) GoalPauseFor(_ context.Context, sessionID string) error {
	f.calls = append(f.calls, "pause:"+sessionID)
	return nil
}

func (f *goalControllerFake) GoalContinueFor(_ context.Context, sessionID string) error {
	f.calls = append(f.calls, "continue:"+sessionID)
	return nil
}

func TestSessionGoalInvocationsForwardExplicitSession(t *testing.T) {
	fake := &goalControllerFake{}
	handlers := newSessionGoalInvocations(fake)
	cases := []struct {
		method string
		action string
	}{
		{method: apphub.UnitMethodGoalPause, action: "pause"},
		{method: apphub.UnitMethodGoalContinue, action: "continue"},
	}
	for _, one := range cases {
		result, err := handlers[one.method](context.Background(), json.RawMessage(`{"session_id":"s-goal"}`))
		if err != nil {
			t.Fatalf("%s: %v", one.method, err)
		}
		got := result.(contracthub.GoalControlResult)
		if !got.Accepted || got.SessionID != "s-goal" || got.Action != one.action {
			t.Fatalf("%s result = %+v", one.method, got)
		}
	}
	if len(fake.calls) != 2 || fake.calls[0] != "pause:s-goal" || fake.calls[1] != "continue:s-goal" {
		t.Fatalf("application goal calls = %v", fake.calls)
	}
	if _, err := handlers[apphub.UnitMethodGoalPause](context.Background(), json.RawMessage(`{}`)); err == nil {
		t.Fatal("missing session_id must fail")
	}
}
