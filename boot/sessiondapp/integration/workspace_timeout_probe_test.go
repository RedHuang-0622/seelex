package integration

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubapp "github.com/RedHuang-0622/seelex/boot"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

// TestCrossProcessWorkspaceWriteAndSubmitProbe measures every workspace.write op
// and the SubmitToSessionWithImagesReceipt / turn.on latency breakdown across
// the real hub <-> sessiond process boundary.
func TestCrossProcessWorkspaceWriteAndSubmitProbe(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	requireTaskProcessGate(t)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	providerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		writeTaskSSE(t, w, flusher, map[string]any{
			"choices": []any{map[string]any{
				"index": 0, "delta": map[string]any{"content": "probe-ok"}, "finish_reason": nil,
			}},
		})
		writeTaskSSE(t, w, flusher, map[string]any{
			"choices": []any{map[string]any{
				"index": 0, "delta": map[string]any{}, "finish_reason": "stop",
			}},
		})
		fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	t.Cleanup(providerServer.Close)

	binDir := buildTaskSessiondBinary(t)
	writeTaskAccounts(t, binDir, providerServer.URL)

	dataRoot := t.TempDir()
	stateDir := filepath.Join(dataRoot, "state")
	storePath := filepath.Join(dataRoot, "sessions")
	wsRoot := filepath.Join(dataRoot, "workrepo")
	wsRoot2 := filepath.Join(dataRoot, "workrepo2")
	for _, dir := range []string{stateDir, storePath, wsRoot, wsRoot2} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	if err := os.WriteFile(filepath.Join(wsRoot, "hello.txt"), []byte("hello world\n"), 0o600); err != nil {
		t.Fatalf("write seed file: %v", err)
	}

	pipePath := testPipePath(t)
	hubLog := &syncBuffer{}
	hub, err := hubapp.RunHub(hubapp.HubOptions{
		Version: "ws-probe", Out: hubLog, StateDir: stateDir,
		PipePath: pipePath, StorePath: storePath,
		Limits: apphub.LRULimits{MaxLiveHosts: 4, MaxIdleMinutes: 15},
		BootID: "boot-ws-probe",
	})
	if err != nil {
		t.Fatalf("RunHub: %v\n%s", err, hubLog.String())
	}
	served := make(chan error, 1)
	go func() { served <- hub.Serve() }()
	t.Cleanup(func() {
		if err := hub.Shutdown(); err != nil {
			t.Errorf("hub shutdown: %v", err)
		}
		if err := <-served; err != nil {
			t.Errorf("hub serve: %v", err)
		}
		t.Logf("hub logs:\n%s", hubLog.String())
	})

	const sessionID = "sess-ws-probe"
	control := newLruClient(t, hub, stateDir)
	var created struct {
		Created bool `json:"created"`
	}
	control.ok(contracthub.MethodSessionCreate, map[string]any{
		"session_id": sessionID, "title": "workspace probe",
	}, &created)

	logs := &syncBuffer{}
	process := exec.CommandContext(ctx,
		filepath.Join(binDir, "seelex-sessiond"+startup.ExeSuffix()),
		"--store", storePath,
		"--session-id", sessionID,
		"--state-dir", stateDir,
		"--pipe-path", pipePath,
	)
	process.Dir = binDir
	process.Env = append(os.Environ(),
		"SEELEX_PLUGINS="+filepath.Join(versionSurfaceRepoRoot(t), "plugins"),
	)
	process.Stdout = logs
	process.Stderr = logs
	if err := process.Start(); err != nil {
		t.Fatalf("start sessiond: %v", err)
	}
	t.Cleanup(func() {
		if process.Process != nil {
			_ = process.Process.Kill()
			_, _ = process.Process.Wait()
		}
		t.Logf("sessiond logs:\n%s", logs.String())
	})
	waitSystemHostRegistered(t, control, sessionID, process.Process.Pid, logs)

	driver := dialSystemSmokeDriver(t, stateDir, pipePath)
	pushes, err := driver.Observe(ctx, port.ObservationOptions{
		ObserverID: "obs-ws-probe",
		DriverID:   "driver-ws-probe",
		Kind:       "gui",
		SessionIDs: []string{sessionID},
		QueueCap:   256,
	})
	if err != nil {
		t.Fatalf("observe: %v", err)
	}
	waitSystemObserverSynced(t, pushes)

	measure := func(name string, fn func() error) {
		t.Helper()
		start := time.Now()
		err := fn()
		dur := time.Since(start)
		t.Logf("[PROBE] %-28s dur=%s err=%v", name, dur.Round(time.Millisecond), err)
		if err != nil {
			t.Errorf("[PROBE FAIL] %s (%s): %v", name, dur.Round(time.Millisecond), err)
		}
	}

	var createdWSID string
	measure("workspace.write(create_batch)", func() error {
		res, err := driver.CreateWorkspacesFor(ctx, sessionID, []dto.WorkspaceCreateRequest{
			{Name: "batch-ws", RootPath: wsRoot2},
		})
		if err == nil && len(res.Workspaces) > 0 {
			createdWSID = res.Workspaces[0].ID
		}
		return err
	})
	measure("workspace.write(create)", func() error {
		return driver.CreateWorkspaceFor(ctx, sessionID, "probe-ws", wsRoot, "")
	})
	measure("workspace.write(tree)", func() error {
		_, err := driver.WorkspaceTreeFor(ctx, sessionID, "", 2)
		return err
	})
	measure("workspace.write(file_count)", func() error {
		_, err := driver.WorkspaceFileCountFor(ctx, sessionID)
		return err
	})
	measure("workspace.write(file)", func() error {
		_, err := driver.WorkspaceFileContentFor(ctx, sessionID, "hello.txt", 4096)
		return err
	})
	measure("workspace.write(write_file)", func() error {
		_, err := driver.WriteWorkspaceFileFor(ctx, sessionID, "hello.txt", "from probe\n")
		return err
	})
	if createdWSID != "" {
		measure("workspace.write(bind)", func() error {
			return driver.BindWorkspaceFor(ctx, sessionID, createdWSID)
		})
	}
	measure("workspace.write(unbind)", func() error {
		return driver.UnbindWorkspaceFor(ctx, sessionID)
	})

	// Measure SubmitToSessionWithImagesReceipt / turn.on breakdown
	for round := 1; round <= 2; round++ {
		t0 := time.Now()
		receipt, err := driver.SubmitToSessionWithImagesReceipt(
			ctx, sessionID, fmt.Sprintf("probe round %d", round), nil, fmt.Sprintf("probe-msg-%d", round),
		)
		submitDur := time.Since(t0)
		if err != nil {
			t.Fatalf("round %d SubmitToSessionWithImagesReceipt (%s): %v", round, submitDur, err)
		}
		t.Logf("[SUBMIT round=%d] rpc_rtt=%s accepted=%v", round, submitDur.Round(time.Millisecond), receipt.Accepted)

		var turnStartedAt, firstChatAt, firstDeltaAt, terminalAt time.Duration
		var terminalKind string
		var kinds []string
		timer := time.NewTimer(20 * time.Second)
	loop:
		for {
			select {
			case push, ok := <-pushes:
				if !ok {
					t.Fatalf("round %d pushes closed", round)
				}
				if !push.IsEvent() {
					continue
				}
				kind, _ := systemEventKind(t, push)
				elapsed := time.Since(t0)
				kinds = append(kinds, fmt.Sprintf("%s@%dms", kind, elapsed.Milliseconds()))
				if kind == contracthub.HostEventTurnStarted && turnStartedAt == 0 {
					turnStartedAt = elapsed
				}
				if (kind == "chat.changed" || kind == "message.added") && firstChatAt == 0 {
					firstChatAt = elapsed
				}
				if kind == contracthub.HostEventItemDelta && firstDeltaAt == 0 {
					firstDeltaAt = elapsed
				}
				if kind == contracthub.HostEventTurnCompleted || kind == contracthub.HostEventTurnFailed || kind == contracthub.HostEventTurnInterrupted {
					terminalAt = elapsed
					terminalKind = kind
					break loop
				}
			case <-timer.C:
				t.Fatalf("round %d turn timeout: kinds=%v", round, kinds)
			}
		}
		timer.Stop()
		t.Logf("[SUBMIT round=%d] turn_started=%s first_chat=%s first_delta=%s terminal(%s)=%s timeline=[%s]",
			round,
			turnStartedAt.Round(time.Millisecond),
			firstChatAt.Round(time.Millisecond),
			firstDeltaAt.Round(time.Millisecond),
			terminalKind,
			terminalAt.Round(time.Millisecond),
			strings.Join(kinds, ", "),
		)
	}
}
