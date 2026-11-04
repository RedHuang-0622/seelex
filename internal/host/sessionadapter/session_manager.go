package sessionadapter

import (
	"fmt"
	"sync"

	"github.com/RedHuang-0622/seelex/store"
)

// SessionManager owns only the Router binding, workspace write scope and
// save/load callbacks used to assemble the session owner.
type SessionManager struct {
	router *store.Router
	mu     sync.Mutex
	saveFn func(sessionID string) error
	loadFn func(sessionID string) error
}

func NewSessionManager() *SessionManager { return &SessionManager{} }

func (m *SessionManager) WithRouter(router *store.Router) *SessionManager {
	m.router = router
	return m
}

func (m *SessionManager) Router() *store.Router { return m.router }

func (m *SessionManager) SetWorkspace(workspaceID string) {
	if m.router != nil {
		m.router.SetWorkspace(workspaceID)
	}
}

func (m *SessionManager) Workspace() string {
	if m.router != nil {
		return m.router.Workspace()
	}
	return ""
}

func (m *SessionManager) InjectSaveLoad(saveFn, loadFn func(sessionID string) error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saveFn = saveFn
	m.loadFn = loadFn
}

func (m *SessionManager) SaveCommitWorkspace(projectID, sessionID string, commit store.Commit) error {
	if m == nil || m.router == nil {
		return fmt.Errorf("session: commit storage is unavailable (router not attached)")
	}
	return m.router.SaveCommitWorkspace(projectID, sessionID, commit)
}

func (m *SessionManager) SaveCurrent(sessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.saveFn == nil {
		return fmt.Errorf("session: saveFn not injected")
	}
	return m.saveFn(sessionID)
}

func (m *SessionManager) Resume(sessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loadFn == nil {
		return fmt.Errorf("session: loadFn not injected")
	}
	return m.loadFn(sessionID)
}
