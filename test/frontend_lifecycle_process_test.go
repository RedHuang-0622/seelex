package test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/boot"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/internal/hubwire"
)

func waitForHubPipe(t *testing.T, stateDir, pipe string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if endpoint, err := boot.ReadHubEndpoint(stateDir); err == nil && endpoint.Pipe == pipe {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("hub endpoint did not appear")
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// TestSplitStartupReusesExistingHubProcess locks the startup item: the
// frontend-adjacent supervisor probes the user's state dir first and reuses a
// live hub instead of spawning a second one.
func TestSplitStartupReusesExistingHubProcess(t *testing.T) {
	requireProcessGate(t)
	workDir := t.TempDir()
	binDir := filepath.Join(workDir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	hubBinary := buildInfraBinary(t, binDir, "seelex-hub", "./infra/hub")
	dataRoot := filepath.Join(workDir, "data")
	stateDir := filepath.Join(workDir, "state")
	if err := os.MkdirAll(dataRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	pipe := residencyPipe(t)
	hub := exec.Command(hubBinary,
		"--state-dir="+stateDir,
		"--store-path="+filepath.Join(dataRoot, "sessions"),
		"--pipe-path="+pipe,
	)
	hub.Stdout = testWriter{t}
	hub.Stderr = testWriter{t}
	if err := hub.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = hub.Process.Kill()
		_ = hub.Wait()
	})
	waitForHubPipe(t, stateDir, pipe)
	supervisor, err := boot.NewSupervisor(boot.SupervisorOptions{
		StateDir: stateDir, StorePath: filepath.Join(dataRoot, "sessions"),
		PipePath: pipe, HubBinary: hubBinary, Out: testWriter{t},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := supervisor.EnsureHub(ctx); err != nil {
		t.Fatal(err)
	}
	if supervisor.HubOwned() {
		t.Fatal("startup spawned a second hub despite a live instance in the user state dir")
	}
	if hubPID, _ := supervisor.Pids(); hubPID != 0 {
		t.Fatalf("reused hub must not be owned as pid=%d", hubPID)
	}
}

// TestLastFrontendDisconnectExitsIdleHubProcess covers the process-level
// lifecycle gap: after the only frontend connection disappears and no
// sessiond is registered, a hub started with --exit-when-drained must exit on
// its own instead of becoming an unclosable background process.
func TestLastFrontendDisconnectExitsIdleHubProcess(t *testing.T) {
	requireProcessGate(t)
	workDir := t.TempDir()
	binDir := filepath.Join(workDir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	hubBinary := buildInfraBinary(t, binDir, "seelex-hub", "./infra/hub")
	dataRoot := filepath.Join(workDir, "data")
	stateDir := filepath.Join(workDir, "state")
	if err := os.MkdirAll(dataRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	pipe := residencyPipe(t)
	hub := exec.Command(hubBinary,
		"--state-dir="+stateDir,
		"--store-path="+filepath.Join(dataRoot, "sessions"),
		"--pipe-path="+pipe,
		"--exit-when-drained",
	)
	hub.Stdout = testWriter{t}
	hub.Stderr = testWriter{t}
	if err := hub.Start(); err != nil {
		t.Fatal(err)
	}
	hubDone := make(chan error, 1)
	go func() { hubDone <- hub.Wait() }()
	t.Cleanup(func() {
		if hub.Process != nil {
			_ = hub.Process.Kill()
		}
	})
	waitForHubPipe(t, stateDir, pipe)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := hubwire.Dial(ctx, pipe, 5*time.Second)
	if err != nil {
		t.Fatalf("dial hub: %v", err)
	}
	readSide, writeSide, writeExtra, splitErr := hubwire.SplitDuplex(conn)
	if splitErr != nil {
		_ = conn.Close()
		t.Fatalf("split duplex: %v", splitErr)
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
		InstallID: hubwire.InstallID(stateDir),
		DriverID:  "gui-process-close",
		Kind:      "gui",
	})
	if err != nil {
		_ = conn.Close()
		t.Fatalf("hubclient.Dial: %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("close frontend connection: %v", err)
	}

	select {
	case err := <-hubDone:
		if err != nil {
			t.Fatalf("idle hub exited with error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("最后一个 frontend 断开且无 sessiond 时，hub 进程仍常驻")
	}
}
