package server

import (
	"context"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestCapacitySessionIDsExcludeTeamworkExecutionSessions(t *testing.T) {
	got := capacitySessionIDs([]string{
		"sess_1",
		"sess_1-team-exec",
		"sess_1-team-exec-wi-wi-a",
		"sess_2",
	})
	if len(got) != 2 || got[0] != "sess_1" || got[1] != "sess_2" {
		t.Fatalf("capacity sessions = %v, want only root sessions", got)
	}
}

func TestAttachedSessionIDsUseExplicitObserverFiltersOnly(t *testing.T) {
	push := apphub.NewFanout(apphub.FanoutOptions{})
	server := &Server{opts: Options{Push: push}}
	filtered, err := push.Register(context.Background(), contracthub.Observation{
		ObserverID: "frontend-a", DriverID: "gui", Kind: "gui", QueueCap: 8,
		Filter: contracthub.ObservationFilter{SessionIDs: []string{"session-a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer filtered.Close()
	all, err := push.Register(context.Background(), contracthub.Observation{
		ObserverID: "frontend-b", DriverID: "headless", Kind: "headless", QueueCap: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer all.Close()

	attached := server.attachedSessionIDs(context.Background())
	if !attached["session-a"] || len(attached) != 1 {
		t.Fatalf("attached sessions = %v, want only explicit filter session-a", attached)
	}
}
