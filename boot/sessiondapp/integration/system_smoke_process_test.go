package integration

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	hubapp "github.com/RedHuang-0622/seelex/boot"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

// TestSplitSystemProcessSmokeOrderingTTFTAndMediaPreparse starts the real hub
// and sessiond process boundary with a deterministic local provider.
func TestSplitSystemProcessSmokeOrderingTTFTAndMediaPreparse(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	requireTaskProcessGate(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	provider := &systemSmokeProvider{}
	providerServer := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		provider.serve(t, writer, request)
	}))
	t.Cleanup(providerServer.Close)

	binDir := buildTaskSessiondBinary(t)
	writeTaskAccounts(t, binDir, providerServer.URL)
	dataRoot := t.TempDir()
	stateDir := filepath.Join(dataRoot, "state")
	storePath := filepath.Join(dataRoot, "sessions")
	for _, dir := range []string{stateDir, storePath} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("create %s: %v", dir, err)
		}
	}
	pipePath := testPipePath(t)
	hubLog := &syncBuffer{}
	hub, err := hubapp.RunHub(hubapp.HubOptions{
		Version: "system-process-smoke", Out: hubLog, StateDir: stateDir,
		PipePath: pipePath, StorePath: storePath,
		Limits: apphub.LRULimits{MaxLiveHosts: 4, MaxIdleMinutes: 15},
		BootID: "boot-system-process-smoke",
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
	})

	const sessionID = "sess-system-process-smoke"
	control := newLruClient(t, hub, stateDir)
	var created struct {
		Created bool `json:"created"`
	}
	control.ok(contracthub.MethodSessionCreate, map[string]any{
		"session_id": sessionID, "title": "system process smoke",
	}, &created)
	if !created.Created {
		t.Fatal("session.create did not create the smoke session")
	}

	logs := &syncBuffer{}
	process := exec.CommandContext(ctx,
		filepath.Join(binDir, "seelex-sessiond"+startup.ExeSuffix()),
		"--store", storePath,
		"--session-id", sessionID,
		"--state-dir", stateDir,
		"--pipe-path", pipePath,
		"--idle-suspend", "120ms",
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
	})
	waitSystemHostRegistered(t, control, sessionID, process.Process.Pid, logs)

	driver := dialSystemSmokeDriver(t, stateDir, pipePath)
	pushes, err := driver.Observe(ctx, port.ObservationOptions{
		ObserverID: "obs-system-smoke",
		DriverID:   "driver-system-smoke",
		Kind:       "gui",
		SessionIDs: []string{sessionID},
		QueueCap:   256,
	})
	if err != nil {
		t.Fatalf("observe: %v", err)
	}
	waitSystemObserverSynced(t, pushes)

	pngData, err := base64.StdEncoding.DecodeString(
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAusB9Wl2nWsAAAAASUVORK5CYII=",
	)
	if err != nil {
		t.Fatal(err)
	}
	beforeAttach := provider.count()
	image, err := driver.AttachUserImageFor(ctx, dto.ComposerImageRequest{
		SessionID: sessionID, Name: "pixel.png", MimeType: "image/png",
		Width: 1, Height: 1, Data: pngData,
	})
	if err != nil {
		t.Fatalf("AttachUserImageFor: %v", err)
	}
	if image.Ref == "" || image.Bytes != len(pngData) || image.Width != 1 || image.Height != 1 {
		t.Fatalf("attached image metadata = %+v", image)
	}
	if got := provider.count(); got != beforeAttach {
		t.Fatalf("media.attach unexpectedly triggered provider calls: before=%d after=%d", beforeAttach, got)
	}

	submitAt := time.Now()
	receipt, err := driver.StartTurn(ctx, port.TurnRequest{
		SessionID: sessionID, ClientMsgID: "msg-smoke-1",
		Text: "先调用工具，再回答。", Attachments: []string{image.Ref},
	})
	if err != nil || !receipt.Accepted {
		t.Fatalf("turn.on: receipt=%+v err=%v", receipt, err)
	}
	first := collectSystemTurn(t, pushes, 20*time.Second)
	if first.firstDelta <= 0 {
		t.Fatalf("no item.delta observed: %v", first.kinds)
	}
	if first.firstDelta > 3*time.Second {
		t.Fatalf("TTFT = %s, want <= 3s", first.firstDelta)
	}
	if first.toolStarted <= 0 || first.toolStarted > 3*time.Second {
		t.Fatalf("tool.started latency = %s, want <= 3s", first.toolStarted)
	}
	if first.toolCompleted <= first.toolStarted || first.toolCompleted > 5*time.Second {
		t.Fatalf("tool.completed timing = %s, started=%s", first.toolCompleted, first.toolStarted)
	}
	assertSystemSubsequence(t, first.kinds, []string{
		contracthub.HostEventTurnStarted,
		contracthub.HostEventItemDelta,
		"tool.started",
		"tool.completed",
		contracthub.HostEventItemDelta,
		contracthub.HostEventTurnCompleted,
	})
	if !first.lastSeqContinuous() {
		t.Fatalf("first turn seq is not contiguous: %v", first.seqs)
	}
	firstBody := provider.body(0)
	if !strings.Contains(firstBody, `"image_url"`) || !strings.Contains(firstBody, "data:image/png;base64,") {
		t.Fatalf("provider request did not carry the uploaded image: %s", firstBody)
	}
	t.Logf("first turn: ttft=%s tool-start=%s tool-complete=%s kinds=%v seqs=%v submit=%s",
		first.firstDelta, first.toolStarted, first.toolCompleted, first.kinds, first.seqs,
		time.Since(submitAt).Round(time.Millisecond))

	time.Sleep(450 * time.Millisecond)
	if alive, rows := processTableHasPID(t, process.Process.Pid); !alive {
		t.Fatalf("sessiond exited during idle suspension:\n%s\n%s", rows, logs.String())
	}
	entry := entryOf(t, control.list(), sessionID)
	if entry.UPID.PID != process.Process.Pid || entry.State != contracthub.SessionStateActive && entry.State != contracthub.SessionStateIdle {
		t.Fatalf("resident session entry changed during idle suspension: %+v", entry)
	}

	secondAt := time.Now()
	receipt, err = driver.StartTurn(ctx, port.TurnRequest{
		SessionID: sessionID, ClientMsgID: "msg-smoke-2", Text: "第二轮继续。",
	})
	if err != nil || !receipt.Accepted {
		t.Fatalf("second turn.on: receipt=%+v err=%v", receipt, err)
	}
	second := collectSystemTurn(t, pushes, 20*time.Second)
	if second.firstDelta <= 0 || second.firstDelta > 3*time.Second {
		t.Fatalf("second turn TTFT = %s, kinds=%v", second.firstDelta, second.kinds)
	}
	if !second.lastSeqContinuous() || second.seqs[0] != first.seqs[len(first.seqs)-1]+1 {
		t.Fatalf("cross-turn seq is not continuous: first=%v second=%v", first.seqs, second.seqs)
	}
	if !strings.Contains(strings.Join(second.deltas, ""), "第二轮完成") {
		t.Fatalf("second turn visible deltas = %v", second.deltas)
	}
	t.Logf("second turn after idle suspension: ttft=%s kinds=%v seqs=%v total=%s",
		second.firstDelta, second.kinds, second.seqs, time.Since(secondAt).Round(time.Millisecond))
}

type systemSmokeProvider struct {
	mu       sync.Mutex
	requests int
	bodies   [][]byte
}

func (provider *systemSmokeProvider) count() int {
	provider.mu.Lock()
	defer provider.mu.Unlock()
	return provider.requests
}

func (provider *systemSmokeProvider) body(index int) string {
	provider.mu.Lock()
	defer provider.mu.Unlock()
	if index < 0 || index >= len(provider.bodies) {
		return ""
	}
	return string(provider.bodies[index])
}

func (provider *systemSmokeProvider) serve(t *testing.T, writer http.ResponseWriter, request *http.Request) {
	t.Helper()
	defer request.Body.Close()
	body, err := io.ReadAll(request.Body)
	if err != nil {
		http.Error(writer, err.Error(), http.StatusBadRequest)
		return
	}
	provider.mu.Lock()
	provider.requests++
	call := provider.requests
	provider.bodies = append(provider.bodies, body)
	provider.mu.Unlock()

	writer.Header().Set("Content-Type", "text/event-stream")
	flusher, ok := writer.(http.Flusher)
	if !ok {
		http.Error(writer, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	switch call {
	case 1:
		writeTaskSSE(t, writer, flusher, map[string]any{
			"choices": []any{map[string]any{
				"index": 0, "delta": map[string]any{"content": "先查时间。"}, "finish_reason": nil,
			}},
		})
		writeTaskSSE(t, writer, flusher, map[string]any{
			"choices": []any{map[string]any{
				"index": 0,
				"delta": map[string]any{
					"tool_calls": []any{map[string]any{
						"index": 0, "id": "call-system-time", "type": "function",
						"function": map[string]any{"name": "get_time", "arguments": "{}"},
					}},
				},
				"finish_reason": "tool_calls",
			}},
		})
	case 2:
		time.Sleep(20 * time.Millisecond)
		for _, chunk := range []string{"工具已经返回，", "现在回答。"} {
			writeTaskSSE(t, writer, flusher, map[string]any{
				"choices": []any{map[string]any{
					"index": 0, "delta": map[string]any{"content": chunk}, "finish_reason": nil,
				}},
			})
			time.Sleep(20 * time.Millisecond)
		}
		writeTaskSSE(t, writer, flusher, map[string]any{
			"choices": []any{map[string]any{
				"index": 0, "delta": map[string]any{}, "finish_reason": "stop",
			}},
		})
	default:
		for _, chunk := range []string{"第二轮", "完成。"} {
			writeTaskSSE(t, writer, flusher, map[string]any{
				"choices": []any{map[string]any{
					"index": 0, "delta": map[string]any{"content": chunk}, "finish_reason": nil,
				}},
			})
		}
		writeTaskSSE(t, writer, flusher, map[string]any{
			"choices": []any{map[string]any{
				"index": 0, "delta": map[string]any{}, "finish_reason": "stop",
			}},
		})
	}
	fmt.Fprint(writer, "data: [DONE]\n\n")
	flusher.Flush()
}

type systemTurnEvents struct {
	kinds         []string
	seqs          []uint64
	deltas        []string
	firstDelta    time.Duration
	toolStarted   time.Duration
	toolCompleted time.Duration
}

func (events systemTurnEvents) lastSeqContinuous() bool {
	for index := 1; index < len(events.seqs); index++ {
		if events.seqs[index] != events.seqs[index-1]+1 {
			return false
		}
	}
	return len(events.seqs) > 0
}

func collectSystemTurn(t *testing.T, pushes <-chan port.Push, timeout time.Duration) systemTurnEvents {
	t.Helper()
	events := systemTurnEvents{}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	started := time.Now()
	for {
		select {
		case push, ok := <-pushes:
			if !ok {
				t.Fatalf("observer stream closed: %v", events.kinds)
			}
			if !push.IsEvent() {
				continue
			}
			kind, payload := systemEventKind(t, push)
			events.kinds = append(events.kinds, kind)
			events.seqs = append(events.seqs, push.Seq)
			if kind == contracthub.HostEventItemDelta {
				var delta struct {
					Delta string `json:"delta"`
				}
				_ = json.Unmarshal(payload, &delta)
				if delta.Delta != "" {
					events.deltas = append(events.deltas, delta.Delta)
				}
				if events.firstDelta == 0 {
					events.firstDelta = time.Since(started)
				}
			}
			switch kind {
			case "tool.started":
				events.toolStarted = time.Since(started)
			case "tool.completed":
				events.toolCompleted = time.Since(started)
			}
			if kind == contracthub.HostEventTurnCompleted || kind == contracthub.HostEventTurnFailed ||
				kind == contracthub.HostEventTurnInterrupted {
				return events
			}
		case <-timer.C:
			t.Fatalf("turn did not finish within %s: kinds=%v seqs=%v", timeout, events.kinds, events.seqs)
		}
	}
}

func systemEventKind(t *testing.T, push port.Push) (string, json.RawMessage) {
	t.Helper()
	event, ok := push.HostEvent()
	if !ok {
		t.Fatalf("event push cannot be decoded: %+v", push)
	}
	if event.Kind != contracthub.HostEventApplication {
		return event.Kind, event.Payload
	}
	var application contracthub.ApplicationEventPayload
	if err := json.Unmarshal(event.Payload, &application); err != nil {
		t.Fatalf("decode application.event: %v", err)
	}
	return application.Kind, application.Payload
}

func assertSystemSubsequence(t *testing.T, got, want []string) {
	t.Helper()
	index := 0
	for _, kind := range got {
		if index < len(want) && kind == want[index] {
			index++
		}
	}
	if index != len(want) {
		t.Fatalf("event order is missing %q: got=%v", want[index], got)
	}
}

func waitSystemHostRegistered(t *testing.T, client *lruClient, sessionID string, pid int, logs *syncBuffer) {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		for _, entry := range client.list() {
			if entry.SessionID == sessionID && entry.UPID.PID == pid &&
				(entry.State == contracthub.SessionStateActive || entry.State == contracthub.SessionStateIdle) {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("sessiond did not register in 90s\n%s", logs.String())
}

func dialSystemSmokeDriver(t *testing.T, stateDir, pipePath string) *hubclient.Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := hubsrv.Dial(ctx, pipePath, 10*time.Second)
	if err != nil {
		t.Fatalf("dial hub: %v", err)
	}
	readSide, writeSide, writeExtra, splitErr := hubsrv.SplitDuplex(conn)
	if splitErr != nil {
		t.Fatalf("split driver connection: %v", splitErr)
	}
	client, err := hubclient.Dial(hubclient.Options{
		Link: hubclient.Link{Read: readSide, Write: writeSide, Close: func() error {
			if writeExtra != nil {
				_ = writeExtra.Close()
			}
			return conn.Close()
		}},
		InstallID: hubapp.DeriveInstallID(stateDir),
		DriverID:  "driver-system-smoke",
		Kind:      "gui",
	})
	if err != nil {
		t.Fatalf("driver hello: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func waitSystemObserverSynced(t *testing.T, pushes <-chan port.Push) {
	t.Helper()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for {
		select {
		case push, ok := <-pushes:
			if !ok {
				t.Fatal("observer stream closed before synced")
			}
			if push.Method == port.PushSynced {
				return
			}
		case <-timer.C:
			t.Fatal("observer did not receive synced")
		}
	}
}
