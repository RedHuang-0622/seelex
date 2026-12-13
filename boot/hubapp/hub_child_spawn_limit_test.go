package hubapp

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/kernel/limit"
)

func TestHubChildSpawnMaxPerParentConfigWiring(t *testing.T) {
	prev := limit.Get()
	t.Cleanup(func() { limit.Apply(prev) })

	configured := prev
	configured.ChildSpawnMaxPerParent = 2
	limit.Apply(configured)

	stateDir := t.TempDir()
	storePath := filepath.Join(t.TempDir(), "sessions")
	opts := testHubOptions(t, stateDir, nil)
	opts.Now = time.Now
	opts.StorePath = storePath
	app, err := RunHub(opts)
	if err != nil {
		t.Fatalf("RunHub: %v", err)
	}
	served := make(chan error, 1)
	go func() { served <- app.Serve() }()
	defer func() {
		if err := app.Shutdown(); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	}()

	endpoint, err := ReadHubEndpoint(stateDir)
	if err != nil {
		t.Fatalf("ReadHubEndpoint: %v", err)
	}
	installID := DeriveInstallID(stateDir)
	conn, err := hubsrv.Dial(context.Background(), endpoint.Pipe, 5*time.Second)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()
	writer := contracthub.NewFrameWriter(conn)
	reader := contracthub.NewFrameReader(conn)

	hello, err := contracthub.NewRequestFrame("h1", contracthub.MethodHello, map[string]any{
		"install_id":   installID,
		"expected_hub": endpoint.HubUPID(installID),
		"driver_id":    "parent-host",
		"kind":         "host",
	})
	if err != nil {
		t.Fatalf("NewRequestFrame hello: %v", err)
	}
	writeAndRead(t, writer, reader, hello)

	reg, err := contracthub.NewRequestFrame("r1", contracthub.MethodHostRegister, map[string]any{
		"upid": map[string]any{
			"session_id": "parent-limit",
			"epoch":      0,
			"pid":        101,
			"started_at": "2026-11-01T09:00:00Z",
		},
	})
	if err != nil {
		t.Fatalf("NewRequestFrame host.register: %v", err)
	}
	writeAndRead(t, writer, reader, reg)

	for _, childID := range []string{"child-limit-1", "child-limit-2"} {
		req, err := contracthub.NewRequestFrame("c-"+childID, contracthub.MethodSessionCreate, map[string]any{
			"session_id": childID,
			"child":      map[string]any{"kind": "subagent"},
		})
		if err != nil {
			t.Fatalf("NewRequestFrame session.create: %v", err)
		}
		writeAndRead(t, writer, reader, req)
	}

	req3, err := contracthub.NewRequestFrame("c-child-limit-3", contracthub.MethodSessionCreate, map[string]any{
		"session_id": "child-limit-3",
		"child":      map[string]any{"kind": "subagent"},
	})
	if err != nil {
		t.Fatalf("NewRequestFrame session.create 3: %v", err)
	}
	if err := writer.WriteFrame(req3); err != nil {
		t.Fatalf("WriteFrame 3: %v", err)
	}
	resp3, err := reader.ReadFrame()
	if err != nil {
		t.Fatalf("ReadFrame 3: %v", err)
	}
	if !resp3.Failed() || resp3.Error.Code != contracthub.ErrCodeSessionBusy {
		t.Fatalf("第 3 个下级应因配额=2 被 SESSION_BUSY 拒绝，实得：%+v", resp3)
	}
}

func TestHubChildSpawnMaxPerParentExplicitOptionOverridesConfig(t *testing.T) {
	prev := limit.Get()
	t.Cleanup(func() { limit.Apply(prev) })

	configured := prev
	configured.ChildSpawnMaxPerParent = 5
	limit.Apply(configured)

	stateDir := t.TempDir()
	storePath := filepath.Join(t.TempDir(), "sessions")
	opts := testHubOptions(t, stateDir, nil)
	opts.Now = time.Now
	opts.StorePath = storePath
	opts.ChildSpawnMaxPerParent = 1
	app, err := RunHub(opts)
	if err != nil {
		t.Fatalf("RunHub: %v", err)
	}
	served := make(chan error, 1)
	go func() { served <- app.Serve() }()
	defer func() {
		if err := app.Shutdown(); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	}()

	endpoint, err := ReadHubEndpoint(stateDir)
	if err != nil {
		t.Fatalf("ReadHubEndpoint: %v", err)
	}
	installID := DeriveInstallID(stateDir)
	conn, err := hubsrv.Dial(context.Background(), endpoint.Pipe, 5*time.Second)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()
	writer := contracthub.NewFrameWriter(conn)
	reader := contracthub.NewFrameReader(conn)

	hello, err := contracthub.NewRequestFrame("h1", contracthub.MethodHello, map[string]any{
		"install_id":   installID,
		"expected_hub": endpoint.HubUPID(installID),
		"driver_id":    "parent-host-override",
		"kind":         "host",
	})
	if err != nil {
		t.Fatalf("NewRequestFrame hello: %v", err)
	}
	writeAndRead(t, writer, reader, hello)

	reg, err := contracthub.NewRequestFrame("r1", contracthub.MethodHostRegister, map[string]any{
		"upid": map[string]any{
			"session_id": "parent-override",
			"epoch":      0,
			"pid":        102,
			"started_at": "2026-11-01T09:00:00Z",
		},
	})
	if err != nil {
		t.Fatalf("NewRequestFrame host.register: %v", err)
	}
	writeAndRead(t, writer, reader, reg)

	req1, err := contracthub.NewRequestFrame("c-1", contracthub.MethodSessionCreate, map[string]any{
		"session_id": "child-override-1",
		"child":      map[string]any{"kind": "subagent"},
	})
	if err != nil {
		t.Fatalf("NewRequestFrame 1: %v", err)
	}
	writeAndRead(t, writer, reader, req1)

	req2, err := contracthub.NewRequestFrame("c-2", contracthub.MethodSessionCreate, map[string]any{
		"session_id": "child-override-2",
		"child":      map[string]any{"kind": "subagent"},
	})
	if err != nil {
		t.Fatalf("NewRequestFrame 2: %v", err)
	}
	if err := writer.WriteFrame(req2); err != nil {
		t.Fatalf("WriteFrame 2: %v", err)
	}
	resp2, err := reader.ReadFrame()
	if err != nil {
		t.Fatalf("ReadFrame 2: %v", err)
	}
	if !resp2.Failed() || resp2.Error.Code != contracthub.ErrCodeSessionBusy {
		t.Fatalf("显式 HubOptions.ChildSpawnMaxPerParent=1 时第 2 个下级应被拒绝，实得：%+v", resp2)
	}
}
