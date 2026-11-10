package hubapp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

var pipeCounter uint64

// testPipePath 给每个测试一根独立的管道：测试之间不会互撞，也不会碰生产名
// `\\.\pipe\seelex-hub`（碰上去会把真的 hub 顶掉）。
func testPipePath(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		serial := atomic.AddUint64(&pipeCounter, 1)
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

// TestSecondHubFailsWithoutTouchingEndpoint —— 判据 1：
// 第二个 hub 必须显式退出，且 endpoint 内容一个字节都不许变。
func TestSecondHubFailsWithoutTouchingEndpoint(t *testing.T) {
	stateDir := t.TempDir()
	first, err := RunHub(testHubOptions(t, stateDir, nil))
	if err != nil {
		t.Fatalf("第一个 hub: %v", err)
	}
	defer func() {
		if err := first.Shutdown(); err != nil {
			t.Errorf("第一个 hub Shutdown: %v", err)
		}
	}()
	before, err := os.ReadFile(HubEndpointPath(stateDir))
	if err != nil {
		t.Fatalf("读 endpoint: %v", err)
	}

	second, err := RunHub(testHubOptions(t, stateDir, nil))
	if err == nil {
		_ = second.Shutdown()
		t.Fatalf("第二个 hub 抢到了锁：单实例失效")
	}
	if !errors.Is(err, ErrHubAlreadyRunning) {
		t.Fatalf("期望 ErrHubAlreadyRunning，实得 %v", err)
	}
	t.Logf("第二个 hub 显式退出: %v", err)

	after, err := os.ReadFile(HubEndpointPath(stateDir))
	if err != nil {
		t.Fatalf("读 endpoint（第二次）: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("第二个 hub 覆盖了 endpoint：\n before=%s\n after =%s", before, after)
	}
}

// TestHubShutdownRemovesEndpointAndReleasesLock —— 判据 4 的上半：干净退出不留残留，
// 且锁真的放开了（能在同一个 stateDir 再起一个）。
func TestHubShutdownRemovesEndpointAndReleasesLock(t *testing.T) {
	stateDir := t.TempDir()
	app, err := RunHub(testHubOptions(t, stateDir, nil))
	if err != nil {
		t.Fatalf("RunHub: %v", err)
	}
	if _, err := ReadHubEndpoint(stateDir); err != nil {
		t.Fatalf("启动后应当有 endpoint: %v", err)
	}
	if err := app.Shutdown(); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if _, err := ReadHubEndpoint(stateDir); !errors.Is(err, ErrHubEndpointMissing) {
		t.Fatalf("退出后 endpoint 仍在: %v", err)
	}
	if err := app.Shutdown(); err != nil {
		t.Fatalf("重复 Shutdown 应当无害: %v", err)
	}

	again, err := RunHub(testHubOptions(t, stateDir, nil))
	if err != nil {
		t.Fatalf("上一个 hub 已退出，锁应当已释放: %v", err)
	}
	if err := again.Shutdown(); err != nil {
		t.Fatalf("第二个 hub Shutdown: %v", err)
	}
}

// TestHubTakesOverStaleEndpoint —— 判据 4 的下半：上一个 hub 被强杀留下的 endpoint
// （pid 已不存在 / boot_id 已过期）必须被识别为陈旧并接管，且接管原因要写在启动回显里。
func TestHubTakesOverStaleEndpoint(t *testing.T) {
	stateDir := t.TempDir()
	// pid 999999 在本机不存在；boot_id 也不是本机的——两条都陈旧。
	stale := HubEndpoint{
		Pipe:         `\\.\pipe\seelex-hub-stale`,
		PID:          999999,
		StartedAt:    time.Now().UTC().Add(-time.Hour),
		BootID:       "boot-2025-01-01T00:00:00Z",
		ProtoVersion: contracthub.ProtoVersion,
	}
	if err := WriteHubEndpoint(stateDir, stale); err != nil {
		t.Fatalf("造陈旧 endpoint: %v", err)
	}
	var log bytes.Buffer
	options := testHubOptions(t, stateDir, nil)
	options.Out = &log
	options.BootID = "" // 用真实 boot_id：接管判断要看它
	app, err := RunHub(options)
	if err != nil {
		t.Fatalf("RunHub 应当接管陈旧 endpoint: %v", err)
	}
	defer func() { _ = app.Shutdown() }()

	current, err := ReadHubEndpoint(stateDir)
	if err != nil {
		t.Fatalf("读新 endpoint: %v", err)
	}
	if current.PID != os.Getpid() || current.BootID != CurrentBootID() {
		t.Fatalf("endpoint 未被接管: %+v", current)
	}
	if !strings.Contains(log.String(), "接管陈旧 endpoint") {
		t.Fatalf("启动回显没写接管原因:\n%s", log.String())
	}
	t.Logf("接管记录: %s", strings.TrimSpace(log.String()))
}

// TestHubServesSessionIndexOverPipe —— 判据 3（走真实装配）：
// RunHub → 从磁盘读 endpoint → 连管道 → hello → session.list / board.state 返回真索引内容。
func TestHubServesSessionIndexOverPipe(t *testing.T) {
	stateDir := t.TempDir()
	index := apphub.NewMemoryIndex()
	mustIndexPut(t, index, contracthub.SessionEntry{
		SessionID: "session-pipe", State: contracthub.SessionStateActive, Title: "管道里的一行",
		UpdatedAt: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC),
	})
	var log bytes.Buffer
	options := testHubOptions(t, stateDir, index)
	options.Out = &log
	app, err := RunHub(options)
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
			t.Errorf("Serve 返回错误: %v", err)
		}
	}()

	endpoint, err := ReadHubEndpoint(stateDir)
	if err != nil {
		t.Fatalf("读 endpoint（发现路径）: %v", err)
	}
	installID := DeriveInstallID(stateDir)
	conn, err := hubsrv.Dial(context.Background(), endpoint.Pipe, 5*time.Second)
	if err != nil {
		t.Fatalf("Dial(%q): %v", endpoint.Pipe, err)
	}
	defer conn.Close()
	writer := contracthub.NewFrameWriter(conn)
	reader := contracthub.NewFrameReader(conn)

	hello, err := contracthub.NewRequestFrame("c1", contracthub.MethodHello, map[string]any{
		"install_id":   installID,
		"expected_hub": endpoint.HubUPID(installID),
		"driver_id":    "boot-test",
		"kind":         "tui",
	})
	if err != nil {
		t.Fatalf("构造 hello: %v", err)
	}
	writeAndRead(t, writer, reader, hello)

	list, err := contracthub.NewRequestFrame("c2", contracthub.MethodSessionList, map[string]any{})
	if err != nil {
		t.Fatalf("构造 session.list: %v", err)
	}
	reply := writeAndRead(t, writer, reader, list)
	var listed struct {
		Sessions []contracthub.SessionEntry `json:"sessions"`
		Count    int                        `json:"count"`
	}
	if err := reply.DecodeResult(&listed); err != nil {
		t.Fatalf("解 session.list: %v", err)
	}
	if listed.Count != 1 || len(listed.Sessions) != 1 || listed.Sessions[0].SessionID != "session-pipe" {
		t.Fatalf("session.list 内容不符: %+v", listed)
	}
	t.Logf("session.list -> %+v", listed.Sessions[0])

	board, err := contracthub.NewRequestFrame("c3", contracthub.MethodBoardState, map[string]any{})
	if err != nil {
		t.Fatalf("构造 board.state: %v", err)
	}
	boardReply := writeAndRead(t, writer, reader, board)
	var state struct {
		Hub      contracthub.HubUPID        `json:"hub"`
		Sessions []contracthub.SessionEntry `json:"sessions"`
	}
	if err := boardReply.DecodeResult(&state); err != nil {
		t.Fatalf("解 board.state: %v", err)
	}
	if !state.Hub.Equal(endpoint.HubUPID(installID)) {
		t.Fatalf("board.state.hub=%+v want %+v", state.Hub, endpoint.HubUPID(installID))
	}
	if len(state.Sessions) != 1 {
		t.Fatalf("board.state 未返回索引内容: %+v", state)
	}
	t.Logf("board.state -> hub=%s sessions=%d", state.Hub.Key(), len(state.Sessions))
}

// TestHubPushesEventsOverPipe —— 判据 5 的端到端形态（wi-p1-push-rpc）：
// RunHub 真装配（默认扇出器）→ 走真实发现路径连管道 → observer.register →
// 宿主侧 Publish 一条事件 → 驱动在 wire 上收到 event 帧。
//
// 它盖住的是"最后一公里"：扇出器（wi-p1-push）只把帧放进观察者队列，
// 没有人把队列搬上线；这条判据证明搬上线的循环在**真装配**下也接上了。
func TestHubPushesEventsOverPipe(t *testing.T) {
	stateDir := t.TempDir()
	var log bytes.Buffer
	options := testHubOptions(t, stateDir, nil)
	options.Out = &log
	app, err := RunHub(options)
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
			t.Errorf("Serve 返回错误: %v", err)
		}
	}()
	if app.Push() == nil {
		t.Fatalf("RunHub 没有装配推送扇出器：驱动连上也只能收索引，收不到事件")
	}

	endpoint, err := ReadHubEndpoint(stateDir)
	if err != nil {
		t.Fatalf("读 endpoint（发现路径）: %v", err)
	}
	installID := DeriveInstallID(stateDir)
	conn, err := hubsrv.Dial(context.Background(), endpoint.Pipe, 5*time.Second)
	if err != nil {
		t.Fatalf("Dial(%q): %v", endpoint.Pipe, err)
	}
	defer conn.Close()
	writer := contracthub.NewFrameWriter(conn)
	reader := contracthub.NewFrameReader(conn)

	hello, err := contracthub.NewRequestFrame("c1", contracthub.MethodHello, map[string]any{
		"install_id":   installID,
		"expected_hub": endpoint.HubUPID(installID),
		"driver_id":    "boot-push-test",
		"kind":         "tui",
	})
	if err != nil {
		t.Fatalf("构造 hello: %v", err)
	}
	writeAndRead(t, writer, reader, hello)

	register, err := contracthub.NewRequestFrame("c2", contracthub.MethodObserverRegister, map[string]any{
		"observer_id": "obs-boot",
		"driver_id":   "boot-push-test",
		"kind":        "tui",
		"filter":      map[string]any{"session_ids": []string{"session-push"}},
		"queue_cap":   8,
	})
	if err != nil {
		t.Fatalf("构造 observer.register: %v", err)
	}
	// 回执先于第一帧推送（推送循环在回执写成功之后才起）。
	writeAndRead(t, writer, reader, register)
	if synced := readFrameWithin(t, reader, 5*time.Second); synced.Method != contracthub.MethodSynced {
		t.Fatalf("注册后首帧=%q want synced", synced.Method)
	}

	payload := []byte(`{"text":"第一帧推送"}`)
	if _, err := app.Push().Publish(context.Background(), apphub.Event{
		SessionID: "session-push", Kind: apphub.PushKindEvent, Payload: payload,
	}); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	event := readFrameWithin(t, reader, 5*time.Second)
	if event.Method != contracthub.MethodEvent {
		t.Fatalf("驱动收到的帧=%q want event", event.Method)
	}
	var params apphub.EventParams
	if err := event.DecodeParams(&params); err != nil {
		t.Fatalf("解 event: %v", err)
	}
	if params.SessionID != "session-push" || params.Seq != 1 {
		t.Fatalf("event=%+v want (session-push, seq=1)", params)
	}
	if string(params.Payload) != string(payload) {
		t.Fatalf("event.payload=%s want %s", params.Payload, payload)
	}
	t.Logf("驱动收到第一条推送: session=%s seq=%d payload=%s", params.SessionID, params.Seq, params.Payload)
}

func mustIndexPut(t *testing.T, index apphub.SessionIndex, entry contracthub.SessionEntry) {
	t.Helper()
	if err := index.Put(context.Background(), entry); err != nil {
		t.Fatalf("索引 Put %s: %v", entry.SessionID, err)
	}
}

// writeAndRead 写一帧并读回执，读操作带超时（不靠测试框架的整体超时兜底）。
func writeAndRead(t *testing.T, writer *contracthub.FrameWriter, reader *contracthub.FrameReader,
	frame contracthub.Frame) contracthub.Frame {
	t.Helper()
	if err := writer.WriteFrame(frame); err != nil {
		t.Fatalf("写 %q: %v", frame.Method, err)
	}
	return readFrameWithin(t, reader, 5*time.Second)
}

func readFrameWithin(t *testing.T, reader *contracthub.FrameReader, budget time.Duration) contracthub.Frame {
	t.Helper()
	type outcome struct {
		frame contracthub.Frame
		err   error
	}
	results := make(chan outcome, 1)
	go func() {
		frame, err := reader.ReadFrame()
		results <- outcome{frame, err}
	}()
	select {
	case result := <-results:
		if result.err != nil {
			t.Fatalf("读帧: %v", result.err)
		}
		if result.frame.Failed() {
			t.Fatalf("回执是错误: %s", result.frame.Error.Error())
		}
		return result.frame
	case <-time.After(budget):
		t.Fatalf("读帧超时 %s", budget)
		return contracthub.Frame{}
	}
}
