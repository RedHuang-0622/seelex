package session_runtime

import (
	"errors"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/state"
)

type locateProbeWorkspacePort struct {
	workspaces []model.WorkspaceInfo
	bindings   map[string]string
}

func (w *locateProbeWorkspacePort) List() []model.WorkspaceInfo {
	return append([]model.WorkspaceInfo(nil), w.workspaces...)
}

func (w *locateProbeWorkspacePort) Get(id string) (model.WorkspaceInfo, error) {
	for _, ws := range w.workspaces {
		if ws.ID == id {
			return ws, nil
		}
	}
	return model.WorkspaceInfo{}, errors.New("workspace not found")
}

func (w *locateProbeWorkspacePort) Create(name, rootPath, gitRemote string) (model.WorkspaceInfo, error) {
	ws := model.WorkspaceInfo{ID: name, Name: name, RootPath: rootPath, GitRemote: gitRemote}
	w.workspaces = append(w.workspaces, ws)
	return ws, nil
}

func (w *locateProbeWorkspacePort) DetectGitRemote(rootPath string) string { return "" }

func (w *locateProbeWorkspacePort) Delete(id string) error { return nil }

func (w *locateProbeWorkspacePort) BindSession(sessionID, workspaceID string) error {
	if w.bindings == nil {
		w.bindings = make(map[string]string)
	}
	w.bindings[sessionID] = workspaceID
	return nil
}

func (w *locateProbeWorkspacePort) UnbindSession(sessionID string) error {
	delete(w.bindings, sessionID)
	return nil
}

func (w *locateProbeWorkspacePort) SessionWorkspace(sessionID string) (model.WorkspaceInfo, bool) {
	wsID, ok := w.bindings[sessionID]
	if !ok || wsID == "" {
		return model.WorkspaceInfo{}, false
	}
	ws, err := w.Get(wsID)
	if err != nil {
		return model.WorkspaceInfo{ID: wsID}, true
	}
	return ws, true
}

func (w *locateProbeWorkspacePort) AllBindings() map[string]string {
	return w.SessionWorkspaces()
}

func (w *locateProbeWorkspacePort) SessionWorkspaces() map[string]string {
	out := make(map[string]string, len(w.bindings))
	for k, v := range w.bindings {
		out[k] = v
	}
	return out
}

type locateProbeGranularSessions struct {
	*forkTestSessions
	byProject       map[string][]model.SessionInfo
	sessionsOfCalls map[string]int
}

func (s *locateProbeGranularSessions) SessionsOf(projectID string) []model.SessionInfo {
	if s.sessionsOfCalls == nil {
		s.sessionsOfCalls = make(map[string]int)
	}
	s.sessionsOfCalls[projectID]++
	return append([]model.SessionInfo(nil), s.byProject[projectID]...)
}

func (s *locateProbeGranularSessions) totalSessionsOfCalls() int {
	total := 0
	for _, n := range s.sessionsOfCalls {
		total += n
	}
	return total
}

type locateProbeTitleSessions struct {
	*locateProbeGranularSessions
	titleCalls map[string]int
}

func (s *locateProbeTitleSessions) SaveSessionTitle(sessionID, title string) error { return nil }

func (s *locateProbeTitleSessions) SessionTitle(projectID, sessionID string) (string, bool, error) {
	if s.titleCalls == nil {
		s.titleCalls = make(map[string]int)
	}
	s.titleCalls[projectID]++
	for _, info := range s.byProject[projectID] {
		if info.ID == sessionID {
			return info.Name, true, nil
		}
	}
	return "", false, nil
}

func (s *locateProbeTitleSessions) totalTitleCalls() int {
	total := 0
	for _, n := range s.titleCalls {
		total += n
	}
	return total
}

func newLocateTestCoordinator(sessions contract.SessionPort, ws *locateProbeWorkspacePort) *Coordinator {
	core := &state.Core{
		Deps: contract.Dependencies{
			Sessions:  sessions,
			Workspace: ws,
		},
	}
	return NewCoordinator(Deps{Core: core})
}

func TestLocateSessionResolvedBoundWorkspaceSkipsFullScan(t *testing.T) {
	ws := &locateProbeWorkspacePort{
		workspaces: []model.WorkspaceInfo{
			{ID: "p1", Name: "P1"},
			{ID: "p2", Name: "P2"},
			{ID: "p3", Name: "P3"},
			{ID: "p4", Name: "P4"},
		},
		bindings: map[string]string{"s1": "p2"},
	}

	t.Run("with SessionTitlePort avoids SessionsOf completely", func(t *testing.T) {
		base := &locateProbeGranularSessions{
			forkTestSessions: &forkTestSessions{},
			byProject: map[string][]model.SessionInfo{
				"p2": {{ID: "s1", Name: "Bound Session"}},
			},
		}
		sessions := &locateProbeTitleSessions{locateProbeGranularSessions: base}
		coord := newLocateTestCoordinator(sessions, ws)

		loc, ok := coord.LocateSessionResolved("s1")
		if !ok || loc.WorkspaceID != "p2" || loc.Meta.Name != "Bound Session" || loc.Workspace == nil || loc.Workspace.ID != "p2" {
			t.Fatalf("LocateSessionResolved(s1) = (%+v, %v)", loc, ok)
		}
		if got := base.totalSessionsOfCalls(); got != 0 {
			t.Fatalf("SessionsOf calls = %d, want 0 (bound SessionTitle fast path)", got)
		}
		if got := sessions.totalTitleCalls(); got != 1 || sessions.titleCalls["p2"] != 1 {
			t.Fatalf("SessionTitle calls = %+v, want only p2:1", sessions.titleCalls)
		}
	})

	t.Run("without SessionTitlePort probes only bound project", func(t *testing.T) {
		sessions := &locateProbeGranularSessions{
			forkTestSessions: &forkTestSessions{},
			byProject: map[string][]model.SessionInfo{
				"p2": {{ID: "s1", Name: "Bound Session"}},
			},
		}
		coord := newLocateTestCoordinator(sessions, ws)

		loc, ok := coord.LocateSessionResolved("s1")
		if !ok || loc.WorkspaceID != "p2" || loc.Meta.Name != "Bound Session" {
			t.Fatalf("LocateSessionResolved(s1) = (%+v, %v)", loc, ok)
		}
		if got := sessions.totalSessionsOfCalls(); got != 1 || sessions.sessionsOfCalls["p2"] != 1 {
			t.Fatalf("SessionsOf calls = %+v, want only p2:1", sessions.sessionsOfCalls)
		}
	})
}

func TestLocateSessionResolvedCacheInvalidatesOnDeleteAndRebind(t *testing.T) {
	ws := &locateProbeWorkspacePort{
		workspaces: []model.WorkspaceInfo{
			{ID: "p1", Name: "P1"},
			{ID: "p2", Name: "P2"},
			{ID: "p3", Name: "P3"},
			{ID: "p4", Name: "P4"},
		},
		bindings: map[string]string{},
	}
	base := &locateProbeGranularSessions{
		forkTestSessions: &forkTestSessions{},
		byProject: map[string][]model.SessionInfo{
			"p3": {{ID: "s2", Name: "Unbound Session"}},
		},
	}
	sessions := &locateProbeTitleSessions{locateProbeGranularSessions: base}
	coord := newLocateTestCoordinator(sessions, ws)

	// First lookup probes projects via SessionTitle (0 SessionsOf calls) and caches p3.
	loc, ok := coord.LocateSessionResolved("s2")
	if !ok || loc.WorkspaceID != "p3" || loc.Meta.Name != "Unbound Session" {
		t.Fatalf("first LocateSessionResolved(s2) = (%+v, %v)", loc, ok)
	}
	if got := base.totalSessionsOfCalls(); got != 0 {
		t.Fatalf("first lookup SessionsOf calls = %d, want 0", got)
	}

	// Second lookup hits sessionLocateCache and only validates p3 via 1 SessionTitle call.
	sessions.titleCalls = make(map[string]int)
	loc, ok = coord.LocateSessionResolved("s2")
	if !ok || loc.WorkspaceID != "p3" {
		t.Fatalf("cached LocateSessionResolved(s2) = (%+v, %v)", loc, ok)
	}
	if got := sessions.totalTitleCalls(); got != 1 || sessions.titleCalls["p3"] != 1 {
		t.Fatalf("cached lookup SessionTitle calls = %+v, want only p3:1", sessions.titleCalls)
	}

	// Delete s2 from p3: cache must invalidate and return resolved=false.
	delete(base.byProject, "p3")
	loc, ok = coord.LocateSessionResolved("s2")
	if ok {
		t.Fatalf("after delete LocateSessionResolved(s2) = (%+v, true), want resolved=false", loc)
	}

	// Move s2 to p4 and bind workspace to p4: must resolve p4 immediately.
	base.byProject["p4"] = []model.SessionInfo{{ID: "s2", Name: "Moved Session"}}
	ws.bindings["s2"] = "p4"
	base.sessionsOfCalls = make(map[string]int)
	sessions.titleCalls = make(map[string]int)

	loc, ok = coord.LocateSessionResolved("s2")
	if !ok || loc.WorkspaceID != "p4" || loc.Meta.Name != "Moved Session" {
		t.Fatalf("after rebind LocateSessionResolved(s2) = (%+v, %v)", loc, ok)
	}
	if got := base.totalSessionsOfCalls(); got != 0 {
		t.Fatalf("rebind lookup SessionsOf calls = %d, want 0", got)
	}
	if got := sessions.totalTitleCalls(); got != 1 || sessions.titleCalls["p4"] != 1 {
		t.Fatalf("rebind lookup SessionTitle calls = %+v, want only p4:1", sessions.titleCalls)
	}
}

func TestLocateSessionResolvedTieBreaksDuplicateAcrossProjects(t *testing.T) {
	ws := &locateProbeWorkspacePort{
		workspaces: []model.WorkspaceInfo{
			{ID: "p1", Name: "P1"},
			{ID: "p2", Name: "P2"},
			{ID: "p3", Name: "P3"},
			{ID: "p4", Name: "P4"},
		},
	}
	older := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	newer := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	base := &locateProbeGranularSessions{
		forkTestSessions: &forkTestSessions{},
		byProject: map[string][]model.SessionInfo{
			"p1": {{ID: "s3", Name: "Old Copy", UpdatedAt: older}},
			"p4": {{ID: "s3", Name: "New Copy", UpdatedAt: newer}},
		},
	}
	sessions := &locateProbeTitleSessions{locateProbeGranularSessions: base}
	coord := newLocateTestCoordinator(sessions, ws)

	loc, ok := coord.LocateSessionResolved("s3")
	if !ok || loc.WorkspaceID != "p4" || loc.Meta.Name != "New Copy" {
		t.Fatalf("duplicate LocateSessionResolved(s3) = (%+v, %v), want p4", loc, ok)
	}
	if base.sessionsOfCalls["p1"] != 1 || base.sessionsOfCalls["p4"] != 1 || base.totalSessionsOfCalls() != 2 {
		t.Fatalf("expected SessionsOf only on matching projects p1 and p4, got %+v", base.sessionsOfCalls)
	}
}
