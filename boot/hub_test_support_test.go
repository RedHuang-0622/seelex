package boot

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

var hubSupportPipeCounter uint64

func testPipePath(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		serial := atomic.AddUint64(&hubSupportPipeCounter, 1)
		return fmt.Sprintf(`\\.\pipe\seelex-hub-boot-test-%d-%d`, os.Getpid(), serial)
	}
	return filepath.Join(t.TempDir(), "seelex-hub-test.sock")
}

func testHubOptions(t *testing.T, stateDir string, index apphub.SessionIndex) HubOptions {
	t.Helper()
	return HubOptions{
		Version:  "test-version",
		Out:      io.Discard,
		StateDir: stateDir,
		PipePath: testPipePath(t),
		Index:    index,
		BootID:   "boot-boot-test",
		Now:      func() time.Time { return time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC) },
	}
}

func startTestHub(t *testing.T, options HubOptions) (*HubApp, func()) {
	t.Helper()
	app, err := RunHub(options)
	if err != nil {
		t.Fatalf("RunHub: %v", err)
	}
	served := make(chan error, 1)
	go func() { served <- app.Serve() }()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		if err := app.Shutdown(); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	}
	t.Cleanup(stop)
	return app, stop
}

func dialTestHub(t *testing.T, stateDir string) (*contracthub.FrameWriter, *contracthub.FrameReader, contracthub.HubUPID, func()) {
	t.Helper()
	endpoint, err := ReadHubEndpoint(stateDir)
	if err != nil {
		t.Fatalf("读 endpoint: %v", err)
	}
	installID := DeriveInstallID(stateDir)
	conn, err := hubsrv.Dial(context.Background(), endpoint.Pipe, 5*time.Second)
	if err != nil {
		t.Fatalf("Dial(%q): %v", endpoint.Pipe, err)
	}
	writer := contracthub.NewFrameWriter(conn)
	reader := contracthub.NewFrameReader(conn)
	hello, err := contracthub.NewRequestFrame("c-hello", contracthub.MethodHello, map[string]any{
		"install_id":   installID,
		"expected_hub": endpoint.HubUPID(installID),
		"driver_id":    "boot-test",
		"kind":         "tui",
	})
	if err != nil {
		_ = conn.Close()
		t.Fatalf("构造 hello: %v", err)
	}
	writeAndRead(t, writer, reader, hello)
	return writer, reader, endpoint.HubUPID(installID), func() { _ = conn.Close() }
}

func writeAndRead(t *testing.T, writer *contracthub.FrameWriter, reader *contracthub.FrameReader, frame contracthub.Frame) contracthub.Frame {
	t.Helper()
	if err := writer.WriteFrame(frame); err != nil {
		t.Fatalf("写 %q: %v", frame.Method, err)
	}
	type outcome struct {
		frame contracthub.Frame
		err   error
	}
	results := make(chan outcome, 1)
	go func() {
		reply, err := reader.ReadFrame()
		results <- outcome{reply, err}
	}()
	select {
	case result := <-results:
		if result.err != nil {
			t.Fatalf("读 %q 回执: %v", frame.Method, result.err)
		}
		return result.frame
	case <-time.After(5 * time.Second):
		t.Fatalf("读 %q 回执超时", frame.Method)
		return contracthub.Frame{}
	}
}
