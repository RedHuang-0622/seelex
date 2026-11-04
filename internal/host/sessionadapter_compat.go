package host

import (
	"github.com/RedHuang-0622/seelex/internal/host/sessionadapter"
	"github.com/RedHuang-0622/seelex/store"
)

// Compatibility edge for callers not yet redirected to sessionadapter.
type SessionManager = sessionadapter.SessionManager
type SessionPort = sessionadapter.SessionPort

func NewSessionManager() *SessionManager { return sessionadapter.NewSessionManager() }

func SessionSSHEnvResolver(router *store.Router) func(sessionID, projectID string) string {
	return sessionadapter.SessionSSHEnvResolver(router)
}
