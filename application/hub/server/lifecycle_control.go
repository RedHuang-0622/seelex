package server

import (
	"errors"
	"fmt"
	"strings"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// StopManagedHosts is the hub-owned tray's bounded "stop sessiond, keep the
// board" action. It reuses the same per-host drain/kill commands as
// board.shutdown, but does not put the board itself into draining mode.
func (s *Server) StopManagedHosts(force bool, timeoutMS int) ([]string, error) {
	hosts := s.LiveSessionIDs()
	var failures []error
	for _, sessionID := range hosts {
		if force {
			if err := s.KillHost(sessionID, "hub tray: stop sessiond"); err != nil {
				failures = append(failures, fmt.Errorf("session %s: %w", sessionID, err))
			}
			continue
		}
		if err := s.DrainHost(sessionID, int64(timeoutMS)); err != nil {
			failures = append(failures, fmt.Errorf("session %s: %w", sessionID, err))
		}
	}
	return hosts, errors.Join(failures...)
}

// CloseManagedFrontends revokes and terminates every connected GUI/headless
// frontend while leaving the hub and sessiond hosts alive.
func (s *Server) CloseManagedFrontends(reason string) {
	if strings.TrimSpace(reason) == "" {
		reason = "hub tray: close frontend"
	}
	s.closeAllManagedFrontends(reason, nil)
}

// RequestDefaultShutdown is the tray's full-stop entry. Wait=true makes the
// caller observe the bounded sessiond drain before it tears down the hub.
func (s *Server) RequestDefaultShutdown(mode string, timeoutMS int) (contracthub.BoardShutdownResult, error) {
	return s.RequestBoardShutdown(contracthub.BoardShutdownParams{
		Mode: mode, TimeoutMS: timeoutMS, Wait: true,
	})
}
