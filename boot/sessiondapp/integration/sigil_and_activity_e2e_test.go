package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubapp "github.com/RedHuang-0622/seelex/boot"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/gui"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

// TestSigilSeparationAndActivityStatusCrossProcessE2E 启动真实跨进程链路
// （gui.DriverDependencies -> hubclient -> seelex-hub -> seelex-sessiond），验证：
//  1. `/`、`#`、`$` 三种输入前缀在跨进程快照 + 本地 Completion 过滤下彻底分流，
//     `#` 仅返回 plugin、`$` 仅返回 skill、`/` 绝不串入 plugin；
//  2. 运行中会话的跨进程事件流与权威快照完整携带 tool.started / tool.completed /
//     item.delta / chat.changed 以及可驱动前端 activity-status.js 的运行时结构。
func TestSigilSeparationAndActivityStatusCrossProcessE2E(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	var providerCalls int
	var providerMu sync.Mutex
	providerServer := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		providerMu.Lock()
		providerCalls++
		call := providerCalls
		providerMu.Unlock()

		writer.Header().Set("Content-Type", "text/event-stream")
		flusher, ok := writer.(http.Flusher)
		if !ok {
			http.Error(writer, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		if call == 1 {
			writeTaskSSE(t, writer, flusher, map[string]any{
				"choices": []any{map[string]any{
					"index": 0, "delta": map[string]any{"reasoning_content": "先调用时间工具确认状态。"}, "finish_reason": nil,
				}},
			})
			writeTaskSSE(t, writer, flusher, map[string]any{
				"choices": []any{map[string]any{
					"index": 0,
					"delta": map[string]any{
						"tool_calls": []any{map[string]any{
							"index": 0, "id": "call-e2e-time", "type": "function",
							"function": map[string]any{"name": "get_time", "arguments": "{}"},
						}},
					},
					"finish_reason": "tool_calls",
				}},
			})
		} else {
			for _, chunk := range []string{"工具已执行，", "状态链路正常。"} {
				writeTaskSSE(t, writer, flusher, map[string]any{
					"choices": []any{map[string]any{
						"index": 0, "delta": map[string]any{"content": chunk}, "finish_reason": nil,
					}},
				})
				time.Sleep(15 * time.Millisecond)
			}
			writeTaskSSE(t, writer, flusher, map[string]any{
				"choices": []any{map[string]any{
					"index": 0, "delta": map[string]any{}, "finish_reason": "stop",
				}},
			})
		}
		fmt.Fprint(writer, "data: [DONE]\n\n")
		flusher.Flush()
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
		Version: "sigil-activity-e2e", Out: hubLog, StateDir: stateDir,
		PipePath: pipePath, StorePath: storePath,
		Limits: apphub.LRULimits{MaxLiveHosts: 4, MaxIdleMinutes: 15},
		BootID: "boot-sigil-activity-e2e",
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

	const sessionID = "sess-sigil-activity-e2e"
	control := newLruClient(t, hub, stateDir)
	var created struct {
		Created bool `json:"created"`
	}
	control.ok(contracthub.MethodSessionCreate, map[string]any{
		"session_id": sessionID, "title": "sigil and activity e2e",
	}, &created)
	if !created.Created {
		t.Fatal("session.create did not create e2e session")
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
	deps, view := gui.DriverDependencies(gui.DriverPortSet{
		Reads:     driver,
		Catalog:   driver,
		Turns:     driver,
		Answers:   driver,
		Lifecycle: driver,
	}, gui.DriverOptions{DriverID: "gui-e2e-sigil"})
	view.Select(sessionID)

	snapshot, err := deps.ViewSnapshot.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snapshot.Runtime.InputSuggestions) == 0 {
		t.Fatalf("cross-process snapshot carried empty Runtime.InputSuggestions")
	}

	// ── Part A：跨进程 `/`、`#`、`$` 候选彻底分流 ──
	slashSuggestions, err := deps.Completion.Suggestions(ctx, "/")
	if err != nil {
		t.Fatalf("Suggestions(/): %v", err)
	}
	if len(slashSuggestions) == 0 {
		t.Fatal("Suggestions(/) returned empty")
	}
	hasCommand := false
	for _, s := range slashSuggestions {
		if s.Kind == dto.SuggestionKindCommand {
			hasCommand = true
		}
		if s.Kind == dto.SuggestionKindPlugin {
			t.Fatalf("Suggestions(/) leaked plugin candidate: %+v", s)
		}
	}
	if !hasCommand {
		t.Fatalf("Suggestions(/) missing command candidates: %+v", slashSuggestions)
	}

	hashSuggestions, err := deps.Completion.Suggestions(ctx, "#")
	if err != nil {
		t.Fatalf("Suggestions(#): %v", err)
	}
	if len(hashSuggestions) == 0 {
		t.Fatal("Suggestions(#) returned empty (expected at least built-in 'off' and plugins)")
	}
	for _, s := range hashSuggestions {
		if s.Kind != dto.SuggestionKindPlugin {
			t.Fatalf("Suggestions(#) leaked non-plugin candidate: %+v", s)
		}
	}
	if leaked, err := deps.Completion.Suggestions(ctx, "#clear"); err != nil {
		t.Fatalf("Suggestions(#clear): %v", err)
	} else if len(leaked) != 0 {
		t.Fatalf("Suggestions(#clear) leaked command into plugin prefix: %+v", leaked)
	}

	dollarSuggestions, err := deps.Completion.Suggestions(ctx, "$")
	if err != nil {
		t.Fatalf("Suggestions($): %v", err)
	}
	for _, s := range dollarSuggestions {
		if s.Kind != dto.SuggestionKindSkill {
			t.Fatalf("Suggestions($) leaked non-skill candidate: %+v", s)
		}
	}
	if leaked, err := deps.Completion.Suggestions(ctx, "$clear"); err != nil {
		t.Fatalf("Suggestions($clear): %v", err)
	} else if len(leaked) != 0 {
		t.Fatalf("Suggestions($clear) leaked command into skill prefix: %+v", leaked)
	}

	// ── Part B：跨进程运行态事件流与工具执行活动状态 ──
	pushes, err := driver.Observe(ctx, port.ObservationOptions{
		ObserverID: "obs-sigil-activity",
		DriverID:   "driver-sigil-activity",
		Kind:       "gui",
		SessionIDs: []string{sessionID},
		QueueCap:   256,
	})
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	waitSystemObserverSynced(t, pushes)

	receipt, err := driver.StartTurn(ctx, port.TurnRequest{
		SessionID:   sessionID,
		ClientMsgID: "msg-sigil-activity-1",
		Text:        "请调用工具检查状态。",
	})
	if err != nil || !receipt.Accepted {
		t.Fatalf("StartTurn: receipt=%+v err=%v", receipt, err)
	}

	var sawToolStarted, sawToolCompleted, sawDelta, sawRunningTrue, sawTurnDone bool
	var startedToolName string
	var seenKinds []string
	deadline := time.NewTimer(25 * time.Second)
	defer deadline.Stop()
	for !sawTurnDone {
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for turn completion (runningTrue=%v toolStarted=%v toolCompleted=%v delta=%v kinds=%v)",
				sawRunningTrue, sawToolStarted, sawToolCompleted, sawDelta, seenKinds)
		case push, ok := <-pushes:
			if !ok {
				t.Fatal("observer stream closed unexpectedly")
			}
			if !push.IsEvent() {
				continue
			}
			kind, payload := systemEventKind(t, push)
			seenKinds = append(seenKinds, kind)
			switch kind {
			case "chat.changed":
				var chat struct {
					Running bool `json:"running"`
				}
				if err := json.Unmarshal(payload, &chat); err == nil && chat.Running {
					sawRunningTrue = true
				}
			case "tool.started":
				var toolPayload struct {
					Tool struct {
						Name   string `json:"name"`
						Status string `json:"status"`
					} `json:"tool"`
					Name string `json:"name"`
				}
				_ = json.Unmarshal(payload, &toolPayload)
				startedToolName = toolPayload.Tool.Name
				if startedToolName == "" {
					startedToolName = toolPayload.Name
				}
				sawToolStarted = true
			case "tool.completed":
				sawToolCompleted = true
			case contracthub.HostEventItemDelta, "message.delta", "chat.delta":
				sawDelta = true
			case contracthub.HostEventTurnCompleted, contracthub.HostEventTurnFailed, contracthub.HostEventTurnInterrupted:
				sawTurnDone = true
			}
		}
	}

	if !sawToolStarted || !sawToolCompleted || !sawDelta {
		t.Fatalf("cross-process activity stream incomplete: toolStarted=%v(%q) toolCompleted=%v delta=%v kinds=%v",
			sawToolStarted, startedToolName, sawToolCompleted, sawDelta, seenKinds)
	}

	finalSnapshot, err := deps.ViewSnapshot.Snapshot(ctx)
	if err != nil {
		t.Fatalf("final Snapshot: %v", err)
	}
	if finalSnapshot.Chat.Running {
		t.Fatal("final snapshot still reports chat.running=true after turn completion")
	}
	sawToolMsg := false
	for _, msg := range finalSnapshot.Conversation {
		if msg.Tool != nil && msg.Tool.Name == "get_time" {
			sawToolMsg = true
			break
		}
	}
	if !sawToolMsg {
		t.Fatalf("final cross-process snapshot missing get_time tool call in conversation: %+v", finalSnapshot.Conversation)
	}
}
