package sessiondapp

import (
	"fmt"

	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	seeteamwork "github.com/RedHuang-0622/seelex/backend/multiagent/teamwork"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/kernel/limit"
	storeboard "github.com/RedHuang-0622/seelex/store/board"
	storeteamwork "github.com/RedHuang-0622/seelex/store/teamwork"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// ConfigureTeamwork is the single composition step shared by mono and split
// session hosts. RegisterBuiltins creates the framework shell, but the leader
// tools exist only after SetTeamworkBackend injects the plan store and scope
// resolver. Keeping that injection here prevents the split host from silently
// running without team_plan/team_work/team_dispatch.
func ConfigureTeamwork(
	runtime *assemble.Runtime,
	repository *storeteamwork.Store,
	boards *storeboard.SessionStore,
	workspaces *storeworkspace.Repo,
	limits limit.Limits,
	sessionResetter seeteamwork.SessionResetter,
) error {
	if runtime == nil {
		return fmt.Errorf("teamwork: runtime is not assembled")
	}
	if repository == nil {
		return nil
	}
	keyFor := func(sessionID string) (dto.SessionKey, bool) {
		return sessionKeyFor(workspaces, sessionID)
	}
	if err := runtime.SetTeamworkBackend(assemble.TeamworkBackend{
		Store:                      seeteamwork.NewPlanStore(repository),
		Boards:                     boards,
		JobOutputs:                 seeteamwork.NewOutputStore(repository, keyFor),
		Sessions:                   sessionResetter,
		KeyFor:                     keyFor,
		MaxTeammates:               limits.Team.MaxTeammates,
		MaxJobs:                    limits.Team.MaxJobs,
		TeammateConcurrencyEnabled: limits.Concurrency.Teammate.Enabled,
		TeammateConcurrencyMax:     limits.Concurrency.Teammate.Max,
		ToolFailure: seeteamwork.ToolFailurePolicy{
			Enabled:   limits.Team.WorkItemToolFailure.Enabled,
			Threshold: limits.Team.WorkItemToolFailure.Threshold,
		},
	}); err != nil {
		return fmt.Errorf("teamwork: assemble host backend: %w", err)
	}
	return nil
}
