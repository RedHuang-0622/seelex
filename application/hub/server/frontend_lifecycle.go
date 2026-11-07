package server

import (
	"context"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type frontendBinding struct {
	FrontendID string
	PID        int
	Kind       string
}

func isFrontendKind(kind string) bool {
	switch kind {
	case "gui", "headless", "tui", "bot", "cli":
		return true
	default:
		return false
	}
}

func handleFrontendClose(_ context.Context, s *Server, conn *connState, _ contracthub.Frame) (any, *contracthub.ProtocolError) {
	if s == nil || !s.manageFrontends || s.frontendKiller == nil {
		return nil, protocolError(
			contracthub.ErrCodeCapabilityMissing,
			"hub 未装配 frontend 生命周期管理",
			"使用带本地进程管理能力的 hub；单个 frontend 不得自行终止进程",
		)
	}
	s.shutdownMu.Lock()
	binding, ok := s.frontends[conn]
	if ok {
		conn.closeAfterReply = true
	}
	s.shutdownMu.Unlock()
	if !ok || binding.PID <= 0 {
		return nil, protocolError(
			contracthub.LocalCodeUnknownMethod,
			"当前连接没有可关闭的 frontend 身份",
			"只有通过 hello 上报 gui/headless/tui/bot 身份的连接可以调用 frontend.close",
		)
	}
	return contracthub.FrontendCloseResult{
		Accepted: true, FrontendID: binding.FrontendID, PID: binding.PID,
	}, nil
}

func (s *Server) takeCloseAfterReply(conn *connState) (bool, bool) {
	s.shutdownMu.Lock()
	defer s.shutdownMu.Unlock()
	if conn == nil || !conn.closeAfterReply {
		return false, false
	}
	conn.closeAfterReply = false
	return true, true
}

func (s *Server) closeAllManagedFrontends(reason string, except *connState) {
	if s == nil || !s.manageFrontends || s.frontendKiller == nil {
		return
	}
	s.shutdownMu.Lock()
	targets := make([]*connState, 0, len(s.frontends))
	for conn := range s.frontends {
		if conn == except {
			conn.closeAfterReply = true
			continue
		}
		targets = append(targets, conn)
	}
	s.shutdownMu.Unlock()
	for _, conn := range targets {
		s.closeFrontendConn(conn, reason)
	}
}

func (s *Server) closeFrontendConn(conn *connState, reason string) {
	if s == nil || conn == nil {
		return
	}
	s.shutdownMu.Lock()
	if _, already := s.closingFrontends[conn]; already {
		s.shutdownMu.Unlock()
		return
	}
	binding, ok := s.frontends[conn]
	if !ok {
		s.shutdownMu.Unlock()
		s.closeConn(conn)
		return
	}
	s.closingFrontends[conn] = struct{}{}
	delete(s.frontends, conn)
	if conn.driverCounted {
		conn.driverCounted = false
		if s.driverConns > 0 {
			s.driverConns--
		}
	}
	s.shutdownMu.Unlock()

	s.signalPushStop(conn)
	s.closeConn(conn)
	if binding.PID > 0 && binding.PID != s.opts.Hub.PID && s.frontendKiller != nil {
		if err := s.frontendKiller(binding.PID); err != nil {
			s.logf("frontend lifecycle: kill %s pid=%d (%s): %v", binding.FrontendID, binding.PID, reason, err)
		}
	}
	s.shutdownMu.Lock()
	s.signalDrainedAllLocked()
	s.shutdownMu.Unlock()
	s.signalIdleHub()
}
