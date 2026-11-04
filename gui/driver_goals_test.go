package gui

import (
	"context"
	"testing"
)

type goalActionsFake struct {
	paused    string
	continued string
}

func (f *goalActionsFake) GoalPauseFor(_ context.Context, sessionID string) error {
	f.paused = sessionID
	return nil
}

func (f *goalActionsFake) GoalContinueFor(_ context.Context, sessionID string) error {
	f.continued = sessionID
	return nil
}

func TestDriverGoalsUseCurrentViewSession(t *testing.T) {
	fake := &goalActionsFake{}
	deps, view := DriverDependencies(DriverPortSet{GoalActions: fake}, DriverOptions{
		InitialSessionID: "s-view",
	})
	if err := deps.Goals.GoalPause(context.Background()); err != nil {
		t.Fatalf("GoalPause: %v", err)
	}
	if err := deps.Goals.GoalContinue(context.Background()); err != nil {
		t.Fatalf("GoalContinue: %v", err)
	}
	if fake.paused != "s-view" || fake.continued != "s-view" {
		t.Fatalf("goal actions did not receive view session: %+v", fake)
	}
	view.Select("s-next")
	if err := deps.Goals.GoalPause(context.Background()); err != nil {
		t.Fatalf("GoalPause after Select: %v", err)
	}
	if fake.paused != "s-next" {
		t.Fatalf("GoalPause session = %q", fake.paused)
	}
}
