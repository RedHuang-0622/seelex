package goal

import (
	"context"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	goaldomain "github.com/RedHuang-0622/seelex/kernel/goal"
)

type stubGoalCoord struct {
	finished bool
}

func (s *stubGoalCoord) GoalGovernanceViewFor(string) *dto.GoalGovernanceView { return nil }
func (s *stubGoalCoord) Begin(context.Context, string, goaldomain.BeginRequest) (*goaldomain.GoalRecord, error) {
	return &goaldomain.GoalRecord{ID: "g-1"}, nil
}
func (s *stubGoalCoord) Update(context.Context, string, goaldomain.UpdateRequest) (*goaldomain.GoalRecord, error) {
	return &goaldomain.GoalRecord{ID: "g-1"}, nil
}
func (s *stubGoalCoord) FinishDirect(context.Context, string, goaldomain.FinishRequest, bool) (*goaldomain.GoalRecord, error) {
	s.finished = true
	return &goaldomain.GoalRecord{ID: "g-1"}, nil
}
func (s *stubGoalCoord) StatusFor(string) goaldomain.StatusView { return goaldomain.StatusView{} }

func TestGoalDoneRejectsInFlightDispatch(t *testing.T) {
	coord := &stubGoalCoord{}
	inFlight := 2
	app := New(Deps{
		Coordinator:        func() CoordinatorPort { return coord },
		Refresh:            func(string) {},
		WriteSessionID:     func(context.Context) string { return "sess-1" },
		InFlightDispatches: func(string) int { return inFlight },
	})

	// Default finish must reject when subagent dispatches are in flight.
	if _, err := app.DoneHandler(context.Background(), `{"action":"finish","result":"done"}`); err == nil || !strings.Contains(err.Error(), "在飞") {
		t.Fatalf("expected goal_done rejection with in-flight dispatches, got %v", err)
	}
	if coord.finished {
		t.Fatal("coordinator should not have finished while in-flight dispatches exist")
	}

	// force=true must allow explicit override.
	if _, err := app.DoneHandler(context.Background(), `{"action":"finish","result":"done","force":true}`); err != nil {
		t.Fatalf("expected force=true to override in-flight gate, got %v", err)
	}
	if !coord.finished {
		t.Fatal("expected coordinator to finish with force=true")
	}
}
