package server

import (
	"testing"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestStopManagedHostsDrainsWithoutShuttingDownBoard(t *testing.T) {
	h, clock := newLeaseHarness(t)
	host := h.dialAndHello()
	mustRegister(t, host, hostRun("s-tray-stop", 0, clock.Now()))

	hosts, err := h.server.StopManagedHosts(false, 2000)
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 1 || hosts[0] != "s-tray-stop" {
		t.Fatalf("hosts = %v, want [s-tray-stop]", hosts)
	}
	frame := host.read()
	if frame.Method != contracthub.MethodHostDrain {
		t.Fatalf("host received %q, want %q", frame.Method, contracthub.MethodHostDrain)
	}
	if h.server.Draining() {
		t.Fatal("stopping sessiond hosts must not put the board into global draining")
	}
}
