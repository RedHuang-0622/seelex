package hubapp

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	storeteamwork "github.com/RedHuang-0622/seelex/store/teamwork"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

type hubSubsessionReclaimer struct {
	teams      hubReclaimTeamStore
	sessions   hubReclaimSessionStore
	workspaces *storeworkspace.Repo
}

var _ apphub.SubsessionReclaimer = (*hubSubsessionReclaimer)(nil)

type hubReclaimTeamStore interface {
	ReadPlan(dto.SessionKey) (storeteamwork.Plan, error)
	ReadBindings(dto.SessionKey) ([]storeteamwork.Binding, error)
}

type hubReclaimSessionStore interface {
	DeleteWorkspace(projectID, sessionID string) error
}

func newHubSubsessionReclaimer(
	teams hubReclaimTeamStore,
	sessions hubReclaimSessionStore,
	storePath string,
) (*hubSubsessionReclaimer, error) {
	if teams == nil || sessions == nil {
		return nil, nil
	}
	workspaces, err := storeworkspace.NewRepoWithStore(filepath.Dir(storePath))
	if err != nil {
		return nil, fmt.Errorf("hub: open workspace bindings for subsession reclaim: %w", err)
	}
	return &hubSubsessionReclaimer{teams: teams, sessions: sessions, workspaces: workspaces}, nil
}

// ReclaimSubsession deletes only a session proven to belong to the main
// session's persisted team. Missing targets are already reclaimed, matching
// retry semantics after a partial team_close.
func (owner *hubSubsessionReclaimer) ReclaimSubsession(
	ctx context.Context,
	mainSessionID, targetSessionID, reason string,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if owner == nil || owner.teams == nil || owner.sessions == nil {
		return errors.New("hub: subsession reclaim store is not assembled")
	}
	mainSessionID = strings.TrimSpace(mainSessionID)
	targetSessionID = strings.TrimSpace(targetSessionID)
	if mainSessionID == "" || targetSessionID == "" || mainSessionID == targetSessionID {
		return errors.New("hub: subsession reclaim requires distinct main and target session ids")
	}
	if err := owner.workspaces.Refresh(); err != nil {
		return fmt.Errorf("hub: refresh workspace bindings: %w", err)
	}
	mainWorkspace, ok := owner.workspaces.SessionWorkspace(mainSessionID)
	if !ok || strings.TrimSpace(mainWorkspace.ID) == "" {
		return contracthub.NewProtocolError(
			contracthub.ErrCodeSessionNotFound,
			"main session has no project binding",
		).WithRemedy("resume/bind the team owner session before team_close")
	}
	key := dtoSessionKey(mainWorkspace.ID, mainSessionID)
	plan, err := owner.teams.ReadPlan(key)
	if err != nil {
		return fmt.Errorf("hub: read team plan for %q: %w", mainSessionID, err)
	}
	owned, err := teamOwnsSession(owner.teams, key, plan, targetSessionID)
	if err != nil {
		return err
	}
	if dtoTeamPlanEmpty(plan) || !owned {
		return contracthub.NewProtocolError(
			contracthub.ErrCodeSessionNotFound,
			"target session is not owned by this team",
		).WithRemedy("only team member or Work Item sessions listed in the persisted team plan/bindings may be reclaimed")
	}
	targetProjectID := mainWorkspace.ID
	if targetWorkspace, found := owner.workspaces.SessionWorkspace(targetSessionID); found && strings.TrimSpace(targetWorkspace.ID) != "" {
		targetProjectID = targetWorkspace.ID
	}
	if err := owner.sessions.DeleteWorkspace(targetProjectID, targetSessionID); err != nil {
		return fmt.Errorf("hub: delete reclaimed session %q: %w", targetSessionID, err)
	}
	if _, found := owner.workspaces.SessionWorkspace(targetSessionID); found {
		owner.workspaces.UnbindSession(targetSessionID)
	}
	return nil
}

func dtoSessionKey(projectID, sessionID string) dto.SessionKey {
	return dto.SessionKey{ProjectID: projectID, SessionID: sessionID}
}

func dtoTeamPlanEmpty(plan storeteamwork.Plan) bool {
	return storeteamwork.PlanIsEmpty(plan)
}

func teamOwnsSession(
	teams hubReclaimTeamStore,
	key dto.SessionKey,
	plan storeteamwork.Plan,
	targetSessionID string,
) (bool, error) {
	for _, member := range plan.Members {
		if strings.TrimSpace(member.RoleSessionID) == targetSessionID {
			return true, nil
		}
	}
	rows, err := teams.ReadBindings(key)
	if err != nil {
		return false, fmt.Errorf("hub: read team bindings for %q: %w", key.SessionID, err)
	}
	for _, binding := range rows {
		if strings.TrimSpace(binding.SessionID) == targetSessionID {
			return true, nil
		}
	}
	return false, nil
}
