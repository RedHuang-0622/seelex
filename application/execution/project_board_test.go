package execution

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	worktable "github.com/RedHuang-0622/seelex/kernel/worktable"
)

func TestProjectBoardApplicationTrimsInputsAndBuildsLiveRows(t *testing.T) {
	var workSession string
	application := NewProjectBoard(ProjectBoardDeps{
		WorkTableInputs: func(sessionID string) (*model.PlanState, []dto.TaskRecord, []dto.AsyncRunRecord) {
			workSession = sessionID
			return nil, []dto.TaskRecord{{
				ID: "task:1", Phase: "task", Task: "run", Status: dto.TaskRunning, Kind: "task",
			}}, nil
		},
		WorkTableLimits: func() worktable.Limits {
			return worktable.Limits{WorkTableRows: 10, EvidenceChars: 800, PlanNodeEvents: 10}
		},
		ProjectRoot: func(sessionID string) string {
			if sessionID != " session-a " {
				t.Fatalf("ProjectRoot session = %q", sessionID)
			}
			return "/repo"
		},
		Milestones: func(sessionID string) []dto.SessionMilestone {
			if sessionID != "session-a" {
				t.Fatalf("Milestones session = %q", sessionID)
			}
			return []dto.SessionMilestone{{ID: "m-1", Title: "里程碑一", Status: "running"}}
		},
	})
	rows := application.WorkTableRowsFor(" session-a ")
	if workSession != "session-a" || len(rows) == 0 || rows[0].ID != "task:1" {
		t.Fatalf("WorkTableRowsFor session=%q rows=%+v", workSession, rows)
	}
	if root := application.ProjectRootFor(" session-a "); root != "/repo" {
		t.Fatalf("ProjectRootFor = %q", root)
	}
	milestones := application.ProjectBoardMilestonesFor(" session-a ")
	if len(milestones) != 1 || milestones[0].ID != "m-1" || milestones[0].Title != "里程碑一" {
		t.Fatalf("ProjectBoardMilestonesFor = %+v", milestones)
	}
}

func TestProjectBoardMilestonesReturnsNilWithoutPort(t *testing.T) {
	application := NewProjectBoard(ProjectBoardDeps{
		WorkTableInputs: func(string) (*model.PlanState, []dto.TaskRecord, []dto.AsyncRunRecord) {
			return nil, nil, nil
		},
		WorkTableLimits: func() worktable.Limits { return worktable.Limits{} },
	})
	if milestones := application.ProjectBoardMilestonesFor("session-a"); milestones != nil {
		t.Fatalf("milestones without port = %+v", milestones)
	}
}
