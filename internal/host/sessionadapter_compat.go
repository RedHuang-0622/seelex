package host

import (
	"github.com/RedHuang-0622/seelex/internal/host/sessionadapter"
)

// Compatibility edge for callers not yet redirected to sessionadapter.
type SessionManager = sessionadapter.SessionManager
type SessionPort = sessionadapter.SessionPort

func NewSessionManager() *SessionManager { return sessionadapter.NewSessionManager() }
