package assembly

import (
	"time"

	applicationsession "github.com/RedHuang-0622/seelex/application/session"
	session_runtime "github.com/RedHuang-0622/seelex/application/session/runtime"
	sessionstate "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract/protocol"
)

type sessionDraftComponents struct {
	submission      *applicationsession.DraftSubmissionApplication
	materialization *applicationsession.DraftMaterializationApplication
	entry           *applicationsession.DraftEntryApplication
}

func (service *Service) assembleSessionDraftComponents() {
	materialization := applicationsession.NewDraftMaterialization(applicationsession.DraftMaterializationDeps{
		Snapshot: func() applicationsession.DraftMaterializationSource {
			service.ViewMu.RLock()
			defer service.ViewMu.RUnlock()
			source := applicationsession.DraftMaterializationSource{
				Draft:   service.Core.Snapshot.Session.Draft,
				DraftID: service.Core.Snapshot.Session.ID,
			}
			if service.draft != nil && service.draft.ID != "" {
				source.DraftID = service.draft.ID
			}
			if service.Core.Snapshot.CurrentWorkspace != nil {
				workspace := *service.Core.Snapshot.CurrentWorkspace
				source.Workspace = &workspace
			}
			return source
		},
		BindWorkspace: func(workspace *model.WorkspaceInfo) error {
			if workspace == nil {
				// DraftEntry clears explicit bindings when a user starts a new
				// draft. A draft loaded as the initial view may still rely on the
				// process-level root established by the CLI; materialization must
				// not erase that root merely because no workspace row was selected.
				return nil
			}
			if err := service.bindGlobalProjectRoot(workspace.RootPath); err != nil {
				return err
			}
			service.setWorkspaceWriteScope(workspace.ID)
			return nil
		},
		OpenEngine: service.openSessionEngine,
		Title: func(firstQuestion string) model.SessionTitle {
			return model.SessionTitle{
				Value:       session_runtime.SessionTitle(firstQuestion),
				Source:      "first_request",
				FinalizedAt: time.Now(),
			}
		},
		Commit: func(newID string, title model.SessionTitle) (uint64, bool) {
			workspaceProjection := service.components.workspace.Projection()
			service.ViewMu.Lock()
			service.draft = nil
			service.components.sessions.SetSessionTitleLocked(newID, title)
			adopted := service.Core.Snapshot.Session.Draft && service.Core.Snapshot.Session.ID == newID
			revision := uint64(0)
			if !adopted {
				service.ViewMu.Unlock()
				return revision, false
			}
			service.Core.Snapshot.Session = model.SessionState{ID: newID, Name: title.Value}
			service.sessions.SetActive(newID)
			service.components.tasks.ResetPlanStateLocked()
			service.applyWorkspaceProjectionLocked(workspaceProjection)
			revision = service.components.view.BumpLocked()
			service.ViewMu.Unlock()
			return revision, true
		},
		SwitchTasks: func(newID string) {
			service.Deps.Runtime.SwitchSessionTasks(newID, nil)
		},
		PublishRuntimeProjections: service.publishRuntimeProjections,
		PublishSnapshot: func(revision uint64, sessionID string) {
			service.publishSessionEvent(EventSnapshotChanged, revision, "", sessionID, nil)
		},
		PublishSessionStateChanged: service.publishSessionStateChanged,
		RefreshCatalog: func() {
			service.components.sessions.RequestCatalogRefresh()
		},
		FlushToolRecord: func(sessionID string) {
			service.toolRecords.Flush(sessionID)
		},
		TouchResident: func(sessionID string) {
			service.components.residencyRuntime.TouchResident(sessionID)
		},
	})

	submission := applicationsession.NewDraftSubmission(applicationsession.DraftSubmissionDeps{
		IsDraftTarget: service.isUnmaterializedDraftTarget,
		Transition:    service.transitionView,
		IsInView: func(sessionID string) bool {
			service.ViewMu.RLock()
			defer service.ViewMu.RUnlock()
			return service.draftTargetLocked().InView(sessionID)
		},
		Materialize: materialization.Materialize,
		NotInView:   ErrDraftNotInView,
	})

	entry := applicationsession.NewDraftEntry(applicationsession.DraftEntryDeps{
		Transition: service.transitionView,
		Snapshot: func() applicationsession.DraftEntryState {
			service.ViewMu.RLock()
			defer service.ViewMu.RUnlock()
			state := applicationsession.DraftEntryState{
				Closed:      service.closed,
				Draining:    service.draining,
				Draft:       service.Core.Snapshot.Session.Draft,
				SessionID:   service.Core.Snapshot.Session.ID,
				WorkspaceID: session_runtime.WorkspaceID(service.Core.Snapshot.CurrentWorkspace),
			}
			if unit := service.sessions.Unit(state.SessionID); unit != nil {
				state.CurrentRunning = unit.ChatState().Running
			}
			return state
		},
		HistoryLen: func(sessionID string) int {
			return len(service.engineHistoryFor(sessionID))
		},
		PersistCurrent: func(sessionID, workspaceID string) error {
			service.setWorkspaceWriteScope(workspaceID)
			location := service.components.sessions.LocateSession(sessionID)
			return service.components.sessions.PersistCurrentSession(location, sessionID)
		},
		ClearIdleHistory: service.clearEngineHistoryFor,
		ClearSkill: func() {
			service.promptStack.ClearKind("skill")
		},
		DetachIdleContext: func() {
			if store, ok := service.Deps.Sessions.(session_runtime.SessionContextPort); ok {
				store.DetachSessionContext()
			}
		},
		PrepareDraftSlot: func() applicationsession.DraftSlot {
			service.ViewMu.Lock()
			defer service.ViewMu.Unlock()
			slot := service.draft
			if slot == nil {
				slot = &sessionstate.DraftSlot{ID: service.newDraftSessionIDLocked(), CreatedAt: time.Now()}
				service.draft = slot
			}
			slot.UpdatedAt = time.Now()
			result := applicationsession.DraftSlot{ID: slot.ID}
			if slot.Workspace != nil {
				workspace := *slot.Workspace
				result.Workspace = &workspace
			}
			return result
		},
		ReadProfile: service.readStoredPermissionProfile,
		ClearWorkspaceBindings: func() {
			if service.Deps.Runtime != nil {
				service.unbindGlobalProjectRoot()
			}
			service.setWorkspaceWriteScope("")
		},
		EnterShell: func(slot applicationsession.DraftSlot, storedProfile string) uint64 {
			service.ViewMu.Lock()
			service.enterDraftShellLocked(draftShellOptions{
				sessionID:          slot.ID,
				workspace:          slot.Workspace,
				resetHistoryWindow: true,
				composerFromUnit:   true,
				resetTitle:         true,
				tier: func(sessionID string) {
					service.applyStoredPermissionProfile(sessionID, storedProfile)
				},
			})
			revision := service.components.view.BumpLocked()
			service.ViewMu.Unlock()
			return revision
		},
		PublishRuntimeProjections: service.publishRuntimeProjections,
		SwitchTasks: func(sessionID string) {
			service.Deps.Runtime.SwitchSessionTasks(sessionID, nil)
		},
		ClearSubagentTree: func() {
			_ = service.Deps.Runtime.ClearSubagentTree()
		},
		RefreshWorkTable: func() {
			if service.components.workTableRuntime != nil {
				service.components.workTableRuntime.RefreshFromSources()
			}
		},
		PublishSnapshot: func(revision uint64, sessionID string) {
			service.publishSessionEvent(EventSnapshotChanged, revision, "", sessionID, nil)
		},
		DrainingError: ErrApplicationDraining,
	})
	service.components.sessionDrafts = &sessionDraftComponents{
		submission: submission, materialization: materialization, entry: entry,
	}
}
