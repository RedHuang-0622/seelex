// Package execution owns read-only execution and project-board application
// projections. It does not own task execution, runtime state or persistence.
package execution

import (
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	worktable "github.com/RedHuang-0622/seelex/kernel/worktable"
)

// ProjectBoardDeps supplies the authoritative live inputs for the project
// board. WorkTable owns projection construction; the host owns all state.
type ProjectBoardDeps struct {
	WorkTableInputs func(sessionID string) (*model.PlanState, []dto.TaskRecord, []dto.AsyncRunRecord)
	WorkTableLimits func() worktable.Limits
	ProjectRoot     func(sessionID string) string
	Milestones      func(sessionID string) []dto.SessionMilestone
}

// ProjectBoardApplication coordinates the four project-board read entries.
type ProjectBoardApplication struct {
	deps ProjectBoardDeps
}

// NewProjectBoard constructs the project-board read application.
func NewProjectBoard(deps ProjectBoardDeps) *ProjectBoardApplication {
	return &ProjectBoardApplication{deps: deps}
}

// WorkTableRowsFor returns one session's live worktable projection.
func (application *ProjectBoardApplication) WorkTableRowsFor(sessionID string) []model.WorkItem {
	sessionID = strings.TrimSpace(sessionID)
	plan, tasks, asyncRuns := application.deps.WorkTableInputs(sessionID)
	return worktable.BuildWorkTable(plan, tasks, asyncRuns, application.deps.WorkTableLimits())
}

// ProjectRootFor returns the bound workspace root for the session.
func (application *ProjectBoardApplication) ProjectRootFor(sessionID string) string {
	return application.deps.ProjectRoot(sessionID)
}

// ProjectBoardMilestonesFor returns the optional topology milestones for the session.
func (application *ProjectBoardApplication) ProjectBoardMilestonesFor(sessionID string) []dto.SessionMilestone {
	if application == nil || application.deps.Milestones == nil {
		return nil
	}
	return application.deps.Milestones(strings.TrimSpace(sessionID))
}
