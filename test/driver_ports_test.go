package test

// driver_ports_test.go —— wi-p4-remote-ports 的端到端判据：
//
//	一条**驱动连接**（driver/hubclient，走真的命名管道/域套接字）对着一个**真的
//	hub**（boot.RunHub，真的存储数据根、真的租约仲裁、真的事件落盘）跑完：
//	  1) hello → session.list 返回盘上已有的会话（列表有内容）；
//	  2) observer.register → 先收 synced；
//	  3) turn.on → 宿主收到 host.deliver（输入逐字一致）、回执 accepted；
//	  4) 宿主 host.event.publish 的三个回合事件按 seq 升序推到驱动端。
//
// 这里不做进程内直连：判据要求"驱动只经帧拿数据"，进程内直连证明不了这件事。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

var driverPipeCounter uint64

// driverPipePath 给每个测试一根独立管道：不碰生产名（碰上去会把真的 hub 顶掉）。
func driverPipePath(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		serial := atomic.AddUint64(&driverPipeCounter, 1)
		return fmt.Sprintf(`\\.\pipe\seelex-driver-port-test-%d-%d`, os.Getpid(), serial)
	}
	return filepath.Join(t.TempDir(), "seelex-driver-port.sock")
}

// seedDriverSessions 用真实写入路径造两个会话（标题进索引，消息行进 store）。
func seedDriverSessions(t *testing.T, dataRoot string) {
	t.Helper()
	allowMultiProcess := true
	stores, err := store.OpenStores(dataRoot, storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		t.Fatalf("OpenStores: %v", err)
	}
	for sessionID, title := range map[string]string{"sess-one": "会话一", "sess-two": "会话二"} {
		rows := []store.Event{{
			Seq: 1, Kind: store.EventKindUserInput, Role: "user",
			Content: "你好", CreatedAt: time.Now().UTC(),
		}}
		if err := store.NewCommitWriter(stores.Router).WriteMessages(context.Background(), "", sessionID, rows); err != nil {
			t.Fatalf("写消息行 %s: %v", sessionID, err)
		}
		if _, err := stores.Router.SetSessionTitleWorkspace("", sessionID, title); err != nil {
			t.Fatalf("写标题 %s: %v", sessionID, err)
		}
	}
	if err := stores.Close(); err != nil {
		t.Fatalf("关数据根: %v", err)
	}
}

// fakeHost 是一条**宿主连接**（与 sessiond 走同一条协议）：只做 register / append /
// 收下行命令，不装引擎——本项判据测的是驱动的取数管道，不是回合执行。
//
// 它也会回答 `host.invoke`（W4）：板侧的会话读面走隧道，读请求必须由宿主执行。
// 注册表由用例自己给（`serveInvocations`），没有注册的方法一律回
// METHOD_NOT_IMPLEMENTED——与真宿主 `boot/sessiond_host.go` 的口径逐字一致：
// 隧道不等于任意透传。
type fakeHost struct {
	t       *testing.T
	conn    io.ReadWriteCloser
	extra   io.Closer
	reader  *contracthub.FrameReader
	writer  *contracthub.FrameWriter
	inbound chan contracthub.Frame

	mu      sync.Mutex
	nextID  uint64
	pending map[string]chan contracthub.Frame
	invokes map[string]boot.InvokeHandler
	done    chan struct{}
}

func dialFakeHost(t *testing.T, pipePath, stateDir string) *fakeHost {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := hubsrv.Dial(ctx, pipePath, 10*time.Second)
	if err != nil {
		t.Fatalf("宿主连板失败 pipe=%s: %v", pipePath, err)
	}
	readSide, writeSide, writeExtra, splitErr := hubsrv.SplitDuplex(conn)
	if splitErr != nil {
		t.Fatalf("拆分连接句柄失败: %v", splitErr)
	}
	host := &fakeHost{
		t: t, conn: conn, extra: writeExtra,
		reader: contracthub.NewFrameReader(readSide), writer: contracthub.NewFrameWriter(writeSide),
		pending: make(map[string]chan contracthub.Frame), inbound: make(chan contracthub.Frame, 16),
		done: make(chan struct{}),
	}
	go host.readLoop()
	t.Cleanup(func() {
		if host.extra != nil {
			_ = host.extra.Close()
		}
		_ = host.conn.Close()
	})
	if _, err := host.call(contracthub.MethodHello, map[string]any{
		"install_id": boot.DeriveInstallID(stateDir),
		"driver_id":  "fake-sessiond",
		"kind":       "host",
	}); err != nil {
		t.Fatalf("宿主 hello 失败: %v", err)
	}
	return host
}

func (h *fakeHost) readLoop() {
	for {
		frame, err := h.reader.ReadFrame()
		if err != nil {
			close(h.done)
			return
		}
		if frame.IsRequest() {
			// host.invoke 是**请求/回执配对**：假宿主自己回答，不能塞进 inbound
			// （那条通道是给 deliver/interrupt 这类"单向命令"的）。
			if frame.Method == contracthub.MethodHostInvoke {
				h.answerInvoke(frame)
				continue
			}
			select {
			case h.inbound <- frame:
			default:
			}
			continue
		}
		h.mu.Lock()
		waiter := h.pending[frame.ID]
		delete(h.pending, frame.ID)
		h.mu.Unlock()
		if waiter != nil {
			select {
			case waiter <- frame:
			default:
			}
		}
	}
}

// serveInvocations 给这条假宿主装上 unit 方法注册表（W4 的 `host.invoke`）。
//
// 必须在被调用之前装：注册表为空时板子拿到的是 METHOD_NOT_IMPLEMENTED，
// 那是"这个进程不认这个方法"的诚实回答，不是空内容。
func (h *fakeHost) serveInvocations(invocations map[string]boot.InvokeHandler) {
	h.mu.Lock()
	h.invokes = invocations
	h.mu.Unlock()
}

// answerInvoke 是 `boot/sessiond_host.go` 的 handleInvoke 在测试侧的同一段语义：
// 查注册表 → 执行 → 回执；未注册 → METHOD_NOT_IMPLEMENTED；执行失败 → INVOKE_FAILED。
func (h *fakeHost) answerInvoke(frame contracthub.Frame) {
	fail := func(code, message string) {
		_ = h.writer.WriteFrame(contracthub.NewErrorFrame(frame.ID,
			&contracthub.ProtocolError{Code: code, Message: message}))
	}
	var params contracthub.HostInvokeParams
	if err := frame.DecodeParams(&params); err != nil {
		fail("BAD_FRAME", "host.invoke 参数无法解析: "+err.Error())
		return
	}
	h.mu.Lock()
	handler := h.invokes[params.Method]
	h.mu.Unlock()
	if handler == nil {
		fail("METHOD_NOT_IMPLEMENTED", fmt.Sprintf("假宿主没有注册方法 %q", params.Method))
		return
	}
	result, err := handler(context.Background(), json.RawMessage(params.Params))
	if err != nil {
		fail("INVOKE_FAILED", fmt.Sprintf("方法 %q 执行失败: %v", params.Method, err))
		return
	}
	reply, err := contracthub.NewResultFrame(frame.ID, result)
	if err != nil {
		fail("INVOKE_FAILED", "回执编码失败: "+err.Error())
		return
	}
	_ = h.writer.WriteFrame(reply)
}

func (h *fakeHost) call(method string, params any) (contracthub.Frame, error) {
	h.mu.Lock()
	h.nextID++
	id := fmt.Sprintf("h%d", h.nextID)
	waiter := make(chan contracthub.Frame, 1)
	h.pending[id] = waiter
	h.mu.Unlock()
	frame, err := contracthub.NewRequestFrame(id, method, params)
	if err != nil {
		return contracthub.Frame{}, err
	}
	if err := h.writer.WriteFrame(frame); err != nil {
		return contracthub.Frame{}, err
	}
	select {
	case reply := <-waiter:
		if reply.Error != nil {
			return reply, reply.Error
		}
		return reply, nil
	case <-h.done:
		return contracthub.Frame{}, fmt.Errorf("宿主连接已断")
	case <-time.After(10 * time.Second):
		return contracthub.Frame{}, fmt.Errorf("%s 等回执超时", method)
	}
}

// register 申请写权（epoch=0，由板的 store 分配）。
func (h *fakeHost) register(sessionID string) contracthub.UPID {
	h.t.Helper()
	upid := contracthub.UPID{
		SessionID: sessionID, Epoch: 0, PID: os.Getpid(), StartedAt: time.Now().UTC(),
	}
	reply, err := h.call(contracthub.MethodHostRegister, map[string]any{"upid": upid})
	if err != nil {
		h.t.Fatalf("host.register 失败: %v", err)
	}
	var result struct {
		Lease contracthub.Lease `json:"lease"`
	}
	if err := reply.DecodeResult(&result); err != nil {
		h.t.Fatalf("host.register 回执无法解析: %v", err)
	}
	if result.Lease.Epoch == 0 {
		h.t.Fatalf("板子没有分配 epoch: %+v", result.Lease)
	}
	return result.Lease.UPID
}

// publishEvents sends sessiond-owned facts through the live lane.
func (h *fakeHost) publishEvents(upid contracthub.UPID, events ...contracthub.HostEvent) {
	h.t.Helper()
	live := make([]contracthub.HostLiveEvent, 0, len(events))
	for _, event := range events {
		live = append(live, contracthub.HostLiveEvent{Kind: event.Kind, At: event.At, Payload: event.Payload})
	}
	if _, err := h.call(contracthub.MethodHostEventPublish, contracthub.HostEventPublishParams{
		UPID: upid, Events: live,
	}); err != nil {
		h.t.Fatalf("host.event.publish 失败: %v", err)
	}
}

func (h *fakeHost) nextInbound(timeout time.Duration) (contracthub.Frame, bool) {
	select {
	case frame := <-h.inbound:
		return frame, true
	case <-h.done:
		return contracthub.Frame{}, false
	case <-time.After(timeout):
		return contracthub.Frame{}, false
	}
}

// TestDriverPortsOverHubPipe —— 本条就是判据 1（TUI 取数管道的四条读数）。
func TestDriverPortsOverHubPipe(t *testing.T) {
	stateDir := t.TempDir()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	seedDriverSessions(t, dataRoot)

	pipePath := driverPipePath(t)
	app, err := boot.RunHub(boot.HubOptions{
		Version:   "driver-port-test",
		Out:       io.Discard,
		StateDir:  stateDir,
		PipePath:  pipePath,
		StorePath: storePath,
		BootID:    "boot-driver-port-test",
		Now:       time.Now,
	})
	if err != nil {
		t.Fatalf("RunHub: %v", err)
	}
	served := make(chan error, 1)
	go func() { served <- app.Serve() }()
	t.Cleanup(func() {
		if err := app.Shutdown(); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})

	// ---- 驱动连接：拆双工由装配层做，客户端只拿两条字节流 ----
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := hubsrv.Dial(ctx, pipePath, 10*time.Second)
	if err != nil {
		t.Fatalf("驱动连板失败: %v", err)
	}
	readSide, writeSide, writeExtra, splitErr := hubsrv.SplitDuplex(conn)
	if splitErr != nil {
		t.Fatalf("拆分驱动连接失败: %v", splitErr)
	}
	client, err := hubclient.Dial(hubclient.Options{
		Link: hubclient.Link{Read: readSide, Write: writeSide, Close: func() error {
			if writeExtra != nil {
				_ = writeExtra.Close()
			}
			return conn.Close()
		}},
		InstallID: boot.DeriveInstallID(stateDir),
		DriverID:  "seelex-tui",
		Kind:      "tui",
	})
	if err != nil {
		t.Fatalf("驱动 hello 失败: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	// ---- 判据 1a：会话列表有内容（来自板子的索引，盘上 2 个会话）----
	sessions, err := client.ListSessions(context.Background())
	if err != nil {
		t.Fatalf("session.list: %v", err)
	}
	if len(sessions) != 2 {
		t.Fatalf("session.list 返回 %d 条，期望 2 条: %+v", len(sessions), sessions)
	}
	titles := make(map[string]string, len(sessions))
	for _, session := range sessions {
		titles[session.SessionID] = session.Title
	}
	if titles["sess-one"] != "会话一" || titles["sess-two"] != "会话二" {
		t.Fatalf("列表标题不符: %+v", titles)
	}
	t.Logf("session.list → %d 条：%v", len(sessions), titles)

	// ---- 宿主注册（板子分配 epoch；之后 turn.on 才有投递对象）----
	host := dialFakeHost(t, pipePath, stateDir)
	upid := host.register("sess-one")
	t.Logf("host.register → session=%s epoch=%d", upid.SessionID, upid.Epoch)

	// ---- 判据 1b：观察者注册后第一帧是 synced ----
	pushes, err := client.Observe(context.Background(), port.ObservationOptions{
		ObserverID: "tui-1", DriverID: "seelex-tui", Kind: "tui", QueueCap: 64,
	})
	if err != nil {
		t.Fatalf("observer.register: %v", err)
	}
	first := waitPush(t, pushes, port.PushSynced, 5*time.Second)
	if first.Method != port.PushSynced {
		t.Fatalf("注册后第一帧应为 synced，实际 %q", first.Method)
	}

	// ---- 判据 1c：turn.on → 宿主收到 host.deliver，回执只表示受理 ----
	receipt, err := client.StartTurn(context.Background(), port.TurnRequest{
		SessionID: "sess-one", ClientMsgID: "msg-1", Text: "你好，给我一句话",
	})
	if err != nil {
		t.Fatalf("turn.on: %v", err)
	}
	if !receipt.Accepted || receipt.TurnID == "" {
		t.Fatalf("turn.on 回执不符: %+v", receipt)
	}
	delivered, ok := host.nextInbound(5 * time.Second)
	if !ok {
		t.Fatalf("宿主没收到 host.deliver")
	}
	if delivered.Method != "host.deliver" {
		t.Fatalf("宿主收到的第一条命令应为 host.deliver，实际 %q", delivered.Method)
	}
	var deliver contracthub.HostDeliverParams
	if err := delivered.DecodeParams(&deliver); err != nil {
		t.Fatalf("host.deliver 无法解析: %v", err)
	}
	if deliver.Input.Text != "你好，给我一句话" {
		t.Fatalf("投递的输入被改了: %q", deliver.Input.Text)
	}
	if deliver.TurnID != receipt.TurnID {
		t.Fatalf("投递的 turn_id 与回执不一致: %q vs %q", deliver.TurnID, receipt.TurnID)
	}
	t.Logf("turn.on → accepted turn_id=%s，宿主收到 host.deliver text=%q", receipt.TurnID, deliver.Input.Text)

	// ---- 判据 1d：三个回合事件按 seq 升序推到驱动端 ----
	host.publishEvents(upid,
		contracthub.HostEvent{Kind: contracthub.HostEventTurnStarted,
			Payload: mustJSON(t, contracthub.TurnStartedPayload{TurnID: receipt.TurnID, Epoch: upid.Epoch})},
		contracthub.HostEvent{Kind: contracthub.HostEventItemDelta,
			Payload: mustJSON(t, map[string]any{"turn_id": receipt.TurnID, "delta": "一句话"})},
		contracthub.HostEvent{Kind: contracthub.HostEventTurnCompleted,
			Payload: mustJSON(t, map[string]any{"turn_id": receipt.TurnID})},
	)

	want := []string{
		contracthub.HostEventTurnStarted,
		contracthub.HostEventItemDelta,
		contracthub.HostEventTurnCompleted,
	}
	var gotKinds []string
	var seqs []uint64
	deadline := time.Now().Add(10 * time.Second)
	for len(gotKinds) < len(want) && time.Now().Before(deadline) {
		select {
		case push := <-pushes:
			if !push.IsEvent() {
				continue
			}
			event, ok := push.HostEvent()
			if !ok {
				t.Fatalf("event 推送无法解成宿主事件: %s", string(push.Params))
			}
			gotKinds = append(gotKinds, event.Kind)
			seqs = append(seqs, push.Seq)
		case <-time.After(200 * time.Millisecond):
		}
	}
	if len(gotKinds) != len(want) {
		t.Fatalf("只收到 %v 条事件，期望 %v（驱动队列全量=%d）", gotKinds, want, len(pushes))
	}
	for index := range want {
		if gotKinds[index] != want[index] {
			t.Fatalf("事件顺序不符: got=%v want=%v", gotKinds, want)
		}
		if index > 0 && seqs[index] <= seqs[index-1] {
			t.Fatalf("推送 seq 必须严格递增: %v", seqs)
		}
	}
	if client.Dropped() != 0 {
		t.Fatalf("本地队列不该丢帧，dropped=%d", client.Dropped())
	}
	t.Logf("event 推送 → %v seq=%v", gotKinds, seqs)
}

// mustJSON 把值编成 RawMessage（测试里编不出来属于测试自身 bug）。
func mustJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("编码失败: %v", err)
	}
	return raw
}

// waitPush 等到某个方法的推送（跳过其它方法）。
func waitPush(t *testing.T, pushes <-chan port.Push, method string, timeout time.Duration) port.Push {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case push, ok := <-pushes:
			if !ok {
				t.Fatalf("推送通道已关闭（等 %q）", method)
			}
			if push.Method == method {
				return push
			}
		case <-time.After(100 * time.Millisecond):
		}
	}
	t.Fatalf("等 %q 超时", method)
	return port.Push{}
}
