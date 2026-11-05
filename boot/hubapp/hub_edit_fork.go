package hubapp

import (
	"context"
	"fmt"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	session_runtime "github.com/RedHuang-0622/seelex/application/session/runtime"
	"github.com/RedHuang-0622/seelex/contract"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/limit"
	sessionpolicy "github.com/RedHuang-0622/seelex/kernel/sessionpolicy"
	"github.com/RedHuang-0622/seelex/kernel/state"
	"github.com/RedHuang-0622/seelex/middle/protocol/model"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// hubEditFork is the board-side owner of the child write in
// session.edit_and_fork. The parent sessiond only resolves/validates and
// returns the fork plan; this adapter materializes that plan with the board's
// unrestricted write scope, then binds the child to the parent workspace.
type hubEditFork struct {
	sessions   hubForkStore
	workspaces *storeworkspace.Repo
}

var _ apphub.EditForker = (*hubEditFork)(nil)

func newHubEditFork(sessions hubForkStore, workspaces *storeworkspace.Repo) *hubEditFork {
	return &hubEditFork{sessions: sessions, workspaces: workspaces}
}

func (owner *hubEditFork) CreateFork(ctx context.Context, parentSessionID, childSessionID string, request protocol.ForkRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if owner == nil || owner.workspaces == nil {
		return fmt.Errorf("hub: edit/fork workspace bindings are not assembled")
	}
	if !owner.sessions.ready() {
		return fmt.Errorf("hub: edit/fork store is not assembled")
	}
	parent := strings.TrimSpace(parentSessionID)
	child := strings.TrimSpace(childSessionID)
	if parent == "" || child == "" {
		return fmt.Errorf("hub: edit/fork requires parent and child session ids")
	}
	workspaceID := ""
	if item, ok := owner.workspaces.SessionWorkspace(parent); ok {
		workspaceID = item.ID
	}
	coordinator := newHubSessionCoordinator(owner.sessions)
	forkContext, err := coordinator.PrepareFork(
		session_runtime.Location{WorkspaceID: workspaceID},
		child, parent, request,
	)
	if err != nil {
		return err
	}
	forkContext.Record = sessionpolicy.DeepCopyRecord(forkContext.Record, session_runtime.CloneSessionPlanStack)
	if err := owner.sessions.SaveSessionSnapshotWorkspace(
		workspaceID, child, nil, forkContext.Record, forkContext.Events, forkContext.ToolResults,
	); err != nil {
		return err
	}
	if err := owner.sessions.SaveContextStateWorkspace(workspaceID, child, forkContext.Context); err != nil {
		return err
	}
	if workspaceID != "" {
		owner.workspaces.BindSession(child, workspaceID)
	}
	return nil
}

func (owner *hubEditFork) DeleteFork(ctx context.Context, childSessionID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if owner == nil {
		return nil
	}
	if owner.workspaces != nil {
		owner.workspaces.UnbindSession(childSessionID)
	}
	if owner.sessions.deleteSession == nil {
		return nil
	}
	return owner.sessions.deleteSession(childSessionID)
}

func newHubSessionCoordinator(sessions session_runtime.SessionForkPort) *session_runtime.Coordinator {
	core := state.New(contract.Dependencies{Sessions: hubForkCoordinatorSessions{SessionForkPort: sessions}})
	return session_runtime.NewCoordinator(session_runtime.Deps{
		Core:   core,
		Limits: limit.Get,
		DisplayUserInput: func(value string) string {
			return strings.TrimSpace(value)
		},
	})
}

// hubForkCoordinatorSessions satisfies the broad SessionPort required by
// state.Core while exposing only the fork persistence surface to
// Coordinator.PrepareFork. PrepareFork reads legacy records only when this
// object implements SessionRecordPort; otherwise it correctly derives the
// parent from its durable event stream.
type hubForkCoordinatorSessions struct {
	session_runtime.SessionForkPort
}

func (hubForkCoordinatorSessions) SaveCurrent(string) error {
	return fmt.Errorf("hub fork coordinator does not own current-session writes")
}

func (hubForkCoordinatorSessions) Delete(string) error {
	return fmt.Errorf("hub fork coordinator does not own session deletion")
}

func (hubForkCoordinatorSessions) List() []model.SessionInfo {
	return nil
}

func (hubForkCoordinatorSessions) LoadHistory(string) ([]contract.EngineMessage, error) {
	return nil, fmt.Errorf("hub fork coordinator does not own history reads")
}

func (hubForkCoordinatorSessions) LoadHistoryRange(string, int, int) ([]contract.EngineMessage, int, error) {
	return nil, 0, fmt.Errorf("hub fork coordinator does not own history reads")
}

func (hubForkCoordinatorSessions) SetWorkspace(string) {}

func (hubForkCoordinatorSessions) Workspace() string { return "" }
