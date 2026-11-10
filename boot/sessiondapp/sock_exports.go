package sessiondapp

import (
	"context"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// sock_exports.go —— SessiondHost 的导出面（连接/回合的兼容别名见 hostsock_compat.go，
// 实现在 internal/hostlink）。

// Heartbeat sends one lease-renewing heartbeat.
func (h *SessiondHost) Heartbeat() error {
	return h.heartbeat()
}

// HostConnection returns the live sessiond-to-hub connection for integration tests.
func (h *SessiondHost) HostConnection() *HostConn {
	return h.client
}

// AttachSubsessions installs the process spawner without exposing internal state.
func (h *SessiondHost) AttachSubsessions(spawner *SubsessionSpawner) {
	h.attachSubsessions(spawner)
}

// RunTurnForIntegration executes one raw delivered turn for integration coverage.
func (h *SessiondHost) RunTurnForIntegration(ctx context.Context, params contracthub.HostDeliverParams) error {
	return h.runTurn(ctx, params)
}

// RunningTurn returns the current turn ID, or an empty string when idle.
func (h *SessiondHost) RunningTurn() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.running
}
