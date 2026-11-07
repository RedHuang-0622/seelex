package server

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
)

type recordingFrontendKiller struct {
	mu   sync.Mutex
	pids []int
}

func (killer *recordingFrontendKiller) kill(pid int) error {
	killer.mu.Lock()
	killer.pids = append(killer.pids, pid)
	killer.mu.Unlock()
	return nil
}

func (killer *recordingFrontendKiller) snapshot() []int {
	killer.mu.Lock()
	defer killer.mu.Unlock()
	return append([]int(nil), killer.pids...)
}

func dialFrontendHello(h *harness, driverID string, pid int) *client {
	h.t.Helper()
	c := h.dial()
	c.helloReply = c.mustRequest(contracthub.MethodHello, map[string]any{
		"install_id": testInstallID, "driver_id": driverID, "kind": "gui", "pid": pid,
	})
	return c
}

func TestFrontendCloseRevokesAndKillsOnlyCaller(t *testing.T) {
	killer := &recordingFrontendKiller{}
	h := newHarnessWithOptions(t, Options{
		Index: apphub.NewMemoryIndex(), Leases: apphub.NewMemoryLeases(),
		ManageFrontendLifecycle: true, FrontendKiller: killer.kill,
	})
	first := dialFrontendHello(h, "gui-1", 4101)
	second := dialFrontendHello(h, "gui-2", 4102)

	reply := first.mustRequest(contracthub.MethodFrontendClose, contracthub.FrontendCloseParams{})
	var result contracthub.FrontendCloseResult
	if err := reply.DecodeResult(&result); err != nil {
		t.Fatal(err)
	}
	if !result.Accepted || result.FrontendID != "gui-1" || result.PID != 4101 {
		t.Fatalf("frontend.close result = %+v", result)
	}
	deadline := time.Now().Add(time.Second)
	for len(killer.snapshot()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := killer.snapshot(); len(got) != 1 || got[0] != 4101 {
		t.Fatalf("killed pids = %v, want only 4101", got)
	}
	// 另一个 frontend 仍可读；单个关闭不得触发全局退出。
	second.mustRequest(contracthub.MethodSessionList, map[string]any{})
}

// TestLastFrontendCloseExitsIdleHub prevents the lifecycle dead end where the
// only GUI closes at the same time as the last sessiond, leaving a hub with no
// remaining control surface. A hub with live hosts must stay alive; the
// global-shutdown test covers that path separately.
func TestLastFrontendCloseExitsIdleHub(t *testing.T) {
	killer := &recordingFrontendKiller{}
	h := newHarnessWithOptions(t, Options{
		Index: apphub.NewMemoryIndex(), Leases: apphub.NewMemoryLeases(),
		ManageFrontendLifecycle: true, FrontendKiller: killer.kill,
	})
	frontend := dialFrontendHello(h, "only-gui", 4301)

	frontend.mustRequest(contracthub.MethodFrontendClose, contracthub.FrontendCloseParams{})
	select {
	case <-h.server.Drained():
	case <-time.After(2 * time.Second):
		t.Fatal("最后一个 frontend 关闭且没有在册宿主时，hub 仍未退出")
	}
}

func TestLastFrontendCloseWaitsForLiveSessiondBeforeHubExit(t *testing.T) {
	killer := &recordingFrontendKiller{}
	h := newHarnessWithOptions(t, Options{
		Index: apphub.NewMemoryIndex(), Leases: apphub.NewMemoryLeases(),
		ManageFrontendLifecycle: true, FrontendKiller: killer.kill,
	})
	frontend := dialFrontendHello(h, "last-gui", 4302)
	host := h.dialAndHello()
	upid := mustRegister(t, host, hostRun("s-last-frontend", 0, time.Now().UTC())).Lease.UPID.Normalize()

	frontend.mustRequest(contracthub.MethodFrontendClose, contracthub.FrontendCloseParams{})
	select {
	case <-h.server.Drained():
		t.Fatal("仍有在册 sessiond 时，关闭最后一个 frontend 不得让 hub 退出")
	case <-time.After(150 * time.Millisecond):
	}

	host.mustRequest(contracthub.MethodHostDeregister, map[string]any{"upid": upid})
	select {
	case <-h.server.Drained():
	case <-time.After(2 * time.Second):
		t.Fatal("最后一个 sessiond 也已退出后，无 frontend 的 idle hub 没有退出")
	}
}

// TestHostProbeDisconnectDoesNotExitEmptyHub guards the startup probe: it uses
// kind=host and disconnects before any sessiond registers. That must not be
// mistaken for "a sessiond left and the hub became idle".
func TestHostProbeDisconnectDoesNotExitEmptyHub(t *testing.T) {
	h := newHarness(t)
	probe := h.dial()
	probe.mustRequest(contracthub.MethodHello, map[string]any{
		"install_id": testInstallID, "driver_id": "seelex-supervisor-probe", "kind": "host",
	})
	probe.close()
	select {
	case <-h.server.Drained():
		t.Fatal("host 探针断开不应关闭仍等待 frontend 接入的空 hub")
	case <-time.After(150 * time.Millisecond):
	}
}

// TestHubClientHandshakeCarriesFrontendPID pins the production handshake, not a
// hand-authored hello frame. frontend.close can only work if the hub learns the
// frontend PID from hubclient.Dial itself.
func TestHubClientHandshakeCarriesFrontendPID(t *testing.T) {
	killer := &recordingFrontendKiller{}
	h := newHarnessWithOptions(t, Options{
		Index: apphub.NewMemoryIndex(), Leases: apphub.NewMemoryLeases(),
		ManageFrontendLifecycle: true, FrontendKiller: killer.kill,
	})
	conn, err := Dial(context.Background(), h.path, 5*time.Second)
	if err != nil {
		t.Fatalf("Dial(%q): %v", h.path, err)
	}
	readSide, writeSide, writeExtra, splitErr := SplitDuplex(conn)
	if splitErr != nil {
		readSide, writeSide, writeExtra = conn, conn, nil
	}
	client, err := hubclient.Dial(hubclient.Options{
		Link: hubclient.Link{
			Read: readSide, Write: writeSide, Close: func() error {
				if writeExtra != nil {
					_ = writeExtra.Close()
				}
				return conn.Close()
			},
		},
		InstallID: testInstallID, DriverID: "gui-real-handshake", Kind: "gui",
		CallTimeout: 5 * time.Second,
	})
	if err != nil {
		_ = conn.Close()
		t.Fatalf("hubclient.Dial: %v", err)
	}
	defer func() { _ = client.Close() }()

	receipt, err := client.CloseFrontend(context.Background())
	if err != nil {
		t.Fatalf("frontend.close through production handshake: %v", err)
	}
	if !receipt.Accepted || receipt.FrontendID != "gui-real-handshake" || receipt.PID != os.Getpid() {
		t.Fatalf("frontend.close receipt = %+v, want driver gui-real-handshake pid=%d", receipt, os.Getpid())
	}
	// The hub intentionally skips killing its own PID. The separate
	// TestFrontendCloseRevokesAndKillsOnlyCaller owns the kill-order assertion;
	// this test owns the production handshake fact that made close possible.
}

func TestGlobalShutdownOrdersSessiondThenFrontendsThenHubSignal(t *testing.T) {
	killer := &recordingFrontendKiller{}
	h := newHarnessWithOptions(t, Options{
		Index: apphub.NewMemoryIndex(), Leases: apphub.NewMemoryLeases(),
		ManageFrontendLifecycle: true, FrontendKiller: killer.kill,
	})
	driver := dialFrontendHello(h, "gui-first", 4201)
	other := dialFrontendHello(h, "gui-second", 4202)
	host := h.dialAndHello()
	upid := mustRegister(t, host, hostRun("s-global-order", 0, time.Now().UTC())).Lease.UPID.Normalize()

	replyCh := make(chan contracthub.Frame, 1)
	go func() {
		replyCh <- driver.request(contracthub.MethodBoardShutdown, map[string]any{
			"mode": "drain", "timeout_ms": 2000, "wait": true,
		})
	}()
	if frame := host.read(); frame.Method != contracthub.MethodHostDrain {
		t.Fatalf("host got %q", frame.Method)
	}
	select {
	case frame := <-replyCh:
		t.Fatalf("global shutdown returned before sessiond drained: %+v", frame)
	case <-time.After(100 * time.Millisecond):
	}
	host.request(contracthub.MethodHostDrained, contracthub.HostDrainedParams{
		UPID: upid, AckedSeq: 2, Reason: "global order",
	})
	host.request(contracthub.MethodHostDeregister, map[string]any{"upid": upid})
	select {
	case reply := <-replyCh:
		if reply.Error != nil {
			t.Fatalf("board.shutdown: %v", reply.Error)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("global shutdown did not return after sessiond drain")
	}
	_ = other
	deadline := time.Now().Add(3 * time.Second)
	for {
		pids := killer.snapshot()
		if len(pids) >= 2 {
			if pids[0] != 4202 || pids[1] != 4201 {
				t.Fatalf("frontend kill order = %v, want [4202 4201]", pids)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("frontend processes not all killed: %v", pids)
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case <-h.server.Drained():
	case <-time.After(3 * time.Second):
		t.Fatal("hub did not reach quiescence after all frontends closed")
	}
}
