package sessiondapp

import (
	"context"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// HostConnOptions is the exported connection shape used by the supervisor.
type HostConnOptions = hostConnOptions

// HostConn is the exported sessiond-to-hub connection.
type HostConn = hostConn

// HostHelloInfo is the exported compatibility-matrix input.
type HostHelloInfo = hostHelloInfo

// DialHost connects to a hub and completes the host hello handshake.
func DialHost(opts HostConnOptions) (*HostConn, error) {
	return dialHub(opts)
}

// Call sends one request and waits for its correlated reply.
func (c *hostConn) Call(method string, params, out any) error {
	return c.call(method, params, out)
}

// Hello returns the compatibility facts captured during the handshake.
func (c *hostConn) Hello() HostHelloInfo {
	return c.hello
}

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
