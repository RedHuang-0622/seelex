package gui_test

// driver_deps_live_test.go —— split 形态 GUI 装配器的**真进程级**判据（不开 GUI 窗口）。
//
// 现场是真的（与 `test/driver_ports_test.go` / `test/split_frontend_process_test.go`
// 同一套做法）：
//
//	板：`boot.RunHub`（真 store 数据根、真租约、真事件落盘、真 endpoint 文件）；
//	宿主：`boot.RunHost`（真的会话宿主：注册、写权、`host.invoke` 读面、回合执行）；
//	驱动：`boot.DialDriver` 拿一条**真的** `hubclient.Client`；
//	装配：`boot.DriverPortsFromClient` → `gui.DriverDependencies`（本轮写的那一份）。
//
// 四条判据：
//  1. `deps.SessionCatalog` 列得出会话；
//  2. `deps.ViewSnapshot` 读得到快照（内容来自**宿主**经隧道读的回执，板不查库）；
//  3. `deps.SessionSubmit` 发的一句话**真的落到 sessiond**（宿主收到了原文，且它产出的
//     事件行后来能从快照里读回来）；
//  4. 没接的格（`deps.Accounts`）返回的错误里**说清缺哪个端口 / 对应板上哪条 RPC**。
//
// 为什么用真宿主而不是假连接：判据 3 要证的是"输入经板子进了宿主进程"，假宿主
// 只能证明帧发出去了。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/gui"
	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

const liveSessionID = "sess-gui-split"

var livePipeCounter uint64

// livePipePath 给每条用例一根独立管道（不碰生产名，否则会把真的 hub 顶掉）。
func livePipePath(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		serial := atomic.AddUint64(&livePipeCounter, 1)
		return fmt.Sprintf(`\\.\pipe\seelex-gui-split-deps-%d-%d`, os.Getpid(), serial)
	}
	return filepath.Join(t.TempDir(), "seelex-gui-split.sock")
}

// echoTurn 是**脚本回合**：唯一的替身（真模型要账号与网络，与本判据无关）。
//
// 它做三件事：把收到的输入记下来（判据 3 的第一半）、吐一条带原文的增量、正常收尾。
// 增量经宿主 `host.event.publish` → live lane，所以"这段话真的到了宿主进程"与
// "它产出的行能读回来"是**同一条**证据链。
type echoTurn struct {
	received chan string
	mu       sync.Mutex
	inputs   []string
}

func newEchoTurn() *echoTurn { return &echoTurn{received: make(chan string, 4)} }

func (e *echoTurn) RunTurn(ctx context.Context, sessionID, turnID, input string, emit func(contracthub.HostEvent)) error {
	e.mu.Lock()
	e.inputs = append(e.inputs, input)
	e.mu.Unlock()
	select {
	case e.received <- input:
	default:
	}
	payload, err := json.Marshal(map[string]string{"turn_id": turnID, "delta": "收到：" + input})
	if err != nil {
		return err
	}
	emit(contracthub.HostEvent{Kind: contracthub.HostEventItemDelta, Payload: payload})
	return nil
}

func (e *echoTurn) lastInput() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.inputs) == 0 {
		return ""
	}
	return e.inputs[len(e.inputs)-1]
}

// liveRig 是一次"板 + 宿主 + 驱动 + 装配"的现场。
type liveRig struct {
	deps     gui.Dependencies
	view     *gui.DriverView
	turn     *echoTurn
	stores   *store.Stores
	reported chan string
}

// startLiveRig 摆好现场：真板、真宿主、真驱动连接，折端口 → 装 deps。
func startLiveRig(t *testing.T) *liveRig {
	t.Helper()
	stateDir := t.TempDir()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")

	allowMultiProcess := true
	hostStores, err := store.OpenStores(dataRoot, storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		t.Fatalf("宿主打开数据根: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := hostStores.Close(); closeErr != nil {
			t.Errorf("关宿主数据根: %v", closeErr)
		}
	})

	// 盘上先有一行：判据 2 要读的是"板自己一个字都没有、内容只能来自宿主"的现场。
	seed := []store.Event{{
		Seq: 1, Kind: store.EventKindUserInput, Role: "user", MessageID: "msg-1",
		Content: "盘上第一行", CreatedAt: time.Now().UTC(),
	}}
	if err := store.NewCommitWriter(hostStores.Router).WriteMessages(context.Background(), "", liveSessionID, seed); err != nil {
		t.Fatalf("写盘上会话: %v", err)
	}
	if _, err := hostStores.Router.SetSessionTitleWorkspace("", liveSessionID, "split GUI 会话"); err != nil {
		t.Fatalf("写会话标题: %v", err)
	}

	pipePath := livePipePath(t)
	hubApp, err := boot.RunHub(boot.HubOptions{
		Version: "gui-split-deps-test", Out: io.Discard,
		StateDir: stateDir, PipePath: pipePath, StorePath: storePath,
		BootID: "boot-gui-split-deps-test", Now: time.Now,
	})
	if err != nil {
		t.Fatalf("RunHub: %v", err)
	}
	served := make(chan error, 1)
	go func() { served <- hubApp.Serve() }()
	t.Cleanup(func() {
		if shutdownErr := hubApp.Shutdown(); shutdownErr != nil {
			t.Errorf("hub Shutdown: %v", shutdownErr)
		}
		if serveErr := <-served; serveErr != nil {
			t.Errorf("hub Serve: %v", serveErr)
		}
	})

	turn := newEchoTurn()
	host, err := boot.RunHost(boot.HostOptions{
		PipePath: pipePath, StateDir: stateDir, SessionID: liveSessionID,
		DataRoot: dataRoot, Turn: turn,
		Invocations: boot.SessionReadInvocations(hostStores, storePath),
		Out:         io.Discard, ErrOut: io.Discard,
	})
	if err != nil {
		t.Fatalf("起宿主（sessiond）失败: %v", err)
	}
	go func() { _ = host.Serve() }()
	t.Cleanup(func() { _ = host.Shutdown("测试结束") })

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client, err := boot.DialDriver(ctx, boot.DriverDialOptions{
		StateDir: stateDir, PipePath: pipePath,
		DriverID: "seelex-gui", Kind: "gui", BuildID: "gui-split-deps-test", Out: io.Discard,
	})
	if err != nil {
		t.Fatalf("驱动连板失败: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	// 唯一的折端口入口（D17）：判据要钉的正是"这条真连接折出来的格能跑"。
	ports := boot.DriverPortsFromClient(client)
	if ports.Reads == nil || ports.Turns == nil || ports.Catalog == nil || ports.Lifecycle == nil {
		t.Fatalf("DriverPortsFromClient 折出来的关键格是 nil：%+v", ports)
	}

	reported := make(chan string, 8)
	deps, view := gui.DriverDependencies(gui.DriverPortSet{
		Catalog:      ports.Catalog,
		Reads:        ports.Reads,
		Lifecycle:    ports.Lifecycle,
		Turns:        ports.Turns,
		Answers:      ports.Answers,
		Observations: ports.Observations,
		Residency:    ports.Residency,
	}, gui.DriverOptions{
		DriverID:         "seelex-gui",
		InitialSessionID: liveSessionID,
		Report: func(message string) {
			select {
			case reported <- message:
			default:
			}
		},
	})
	if view == nil {
		t.Fatalf("DriverDependencies 没有交出视图状态")
	}
	return &liveRig{deps: deps, view: view, turn: turn, stores: hostStores, reported: reported}
}

// waitFor 有界轮询（不靠固定 sleep 猜时间）。
func waitFor(t *testing.T, what string, wait func(ctx context.Context) (bool, error)) {
	t.Helper()
	deadline := time.Now().Add(45 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		ready, err := wait(ctx)
		cancel()
		if ready {
			return
		}
		lastErr = err
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s：45s 内没有成立（最后错误：%v）", what, lastErr)
}

// TestGUISplitDependenciesAgainstRealBoardAndSessiond 是本轮的主判据。
func TestGUISplitDependenciesAgainstRealBoardAndSessiond(t *testing.T) {
	if testing.Short() {
		t.Skip("真进程判据（-short 跳过）")
	}
	rig := startLiveRig(t)
	ctx := context.Background()

	// GUI 的观察者注册必须真的过板：视图流只给 Kind/QueueCap/SessionIDs，
	// observer_id 与 driver_id 由 GUI 装配器补齐。
	pushes, err := rig.deps.Observations.Observe(ctx, port.ObservationOptions{
		Kind: "gui", QueueCap: 64, SessionIDs: []string{liveSessionID},
	})
	if err != nil {
		t.Fatalf("GUI observer.register 失败（没有实时事件流）：%v", err)
	}
	waitFor(t, "observer.register 返回 synced", func(ctx context.Context) (bool, error) {
		select {
		case push, ok := <-pushes:
			if !ok {
				return false, errors.New("observer 推送通道已关闭")
			}
			return push.Method == port.PushSynced, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	})

	// —— 判据 1：目录列得出会话（session.list）——
	waitFor(t, "session.list 列出会话", func(context.Context) (bool, error) {
		for _, session := range rig.deps.SessionCatalog.ListSessions(ctx) {
			if session.ID == liveSessionID {
				return true, nil
			}
		}
		return false, nil
	})
	sessions := rig.deps.SessionCatalog.ListSessions(ctx)
	if len(sessions) == 0 || sessions[0].Name == "" {
		t.Fatalf("目录行没有名字（板侧标题没折过来）：%+v", sessions)
	}
	t.Logf("session.list → %d 条，首条 = %+v", len(sessions), sessions[0])

	// —— 判据 2：快照读得到（内容来自宿主隧道）——
	var snapshot struct {
		sessionID string
		rows      int
		hasMore   bool
	}
	waitFor(t, "session.snapshot 读得到盘上那一行", func(context.Context) (bool, error) {
		read, err := rig.deps.ViewSnapshot.Snapshot(ctx)
		if err != nil {
			return false, err
		}
		snapshot.sessionID = read.Session.ID
		snapshot.rows = len(read.Conversation)
		snapshot.hasMore = read.HasMoreHistory
		return read.Session.ID == liveSessionID && len(read.Conversation) >= 1, nil
	})
	t.Logf("session.snapshot → session=%s rows=%d has_more=%v",
		snapshot.sessionID, snapshot.rows, snapshot.hasMore)

	// —— 判据 3：一句话真的落到 sessiond ——
	const sentence = "你好，split GUI"
	beforeJournal, err := rig.stores.Router.ReadFrameworkEventsWorkspace(context.Background(), "", liveSessionID)
	if err != nil {
		t.Fatalf("read framework event baseline: %v", err)
	}
	if err := rig.deps.SessionSubmit.SubmitToSession(ctx, liveSessionID, sentence); err != nil {
		t.Fatalf("turn.on 提交失败: %v", err)
	}
	select {
	case received := <-rig.turn.received:
		if received != sentence {
			t.Fatalf("宿主收到的原文是 %q，期望 %q", received, sentence)
		}
	case <-time.After(45 * time.Second):
		t.Fatalf("45s 内宿主没有收到这一轮（输入没跨过板子）：最后输入=%q", rig.turn.lastInput())
	}
	waitFor(t, "GUI observer 收到宿主产出的事件", func(ctx context.Context) (bool, error) {
		select {
		case push, ok := <-pushes:
			if !ok {
				return false, errors.New("observer 推送通道已关闭")
			}
			return push.Method == port.PushEvent && strings.Contains(string(push.Params), sentence), nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	})
	// 实时事件不得让 hub 再写一份 framework-events：持久事实只允许由
	// sessiond/Application 的既有恢复链产生。
	waitFor(t, "hub journal 不因实时事件增长", func(context.Context) (bool, error) {
		entries, err := rig.stores.Router.ReadFrameworkEventsWorkspace(context.Background(), "", liveSessionID)
		if err != nil {
			return false, err
		}
		return len(entries) == len(beforeJournal), nil
	})

	// —— 判据 4：没接的格说清缺什么 ——
	_, err = rig.deps.Accounts.AccountDetails(ctx, "main")
	if err == nil {
		t.Fatalf("deps.Accounts 返回了 nil：这一格在 split 形态下没有来源")
	}
	var unwired *gui.UnwiredError
	if !errors.As(err, &unwired) {
		t.Fatalf("deps.Accounts 的错误不是 *gui.UnwiredError：%v", err)
	}
	for _, want := range []string{"port.Accounts", "account."} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("账号面的未接线文案要含 %q，实际 %q", want, err.Error())
		}
	}
	t.Logf("deps.Accounts → %v", err)
}
