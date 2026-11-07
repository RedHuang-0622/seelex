//go:build gui

package boot

// split_frontend_gui_test.go —— wi-m9-gui-split 的判据：**split + gui 从拒绝改成装配**。
//
// 四条判据（与工作项逐条对账）：
//
//	1. 放行面：gui 产物里 split 形态**只有 gui** 走装配；tui / headless / backend 各自
//	   给出**说清缺什么**的拒绝（不是一句"不支持"）；
//	2. 装配成功且**不开窗口**：走 `attachSplitGUI`（真板 + 真驱动连接 + 真装配器），
//	   断言 deps 不是 nil、关键格都在、`SessionCatalog` 真列得出会话——全程不调
//	   `gui.Run`（桌面纪律：判据里不许弹窗）；
//	3. 跨进程真证据：真 hub + 真宿主（sessiond 的装配），gui 侧 deps 发一句话，
//	   断言原文落到了宿主的回合入口、并且这一轮的事件进了会话时间线；
//	4. **双观察者**：同一块板上同时挂 TUI 驱动（`tui.DriverClient`，TUI 前端按键落到的那一格）
//	   与 gui 侧观察者（deps 的 `Observations`），两边都收得到事件；关掉 gui 那一条，
//	   TUI 不断线、会话还在。
//
// 为什么用真板真宿主：判据 3/4 要证的是"输入与事件真的过界"，假连接只能证明帧发出去了
// （`gui/driver_deps_live_test.go` 用的是同一套现场，那边钉装配器，这边钉 boot 的装配入口）。

import (
	"context"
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

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/kernel/event"
	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

const splitGUITestSessionID = "sess-split-gui"

// —— 判据 1：放行面只有 gui ——

func TestSplitGUIProductWiresReferenceFrontends(t *testing.T) {
	if len(splitWiredFrontends) != 2 || splitWiredFrontends[0] != "gui" ||
		splitWiredFrontends[1] != "headless" {
		t.Fatalf("gui 产物里 split 放行的形态 = %v，期望 gui + headless（改这一份清单就该说清为什么）",
			splitWiredFrontends)
	}
	if !splitFrontendWired("gui") {
		t.Fatalf("splitFrontendWired(\"gui\") = false：gui 已迁到驱动面（本轮改的就是这件事）")
	}
	if !splitFrontendWired("headless") {
		t.Fatalf("splitFrontendWired(\"headless\") = false：headless 已迁到驱动面")
	}
	for _, frontend := range []string{"tui", "backend", "console", ""} {
		if splitFrontendWired(frontend) {
			t.Fatalf("%q 被放行了：当前只迁 gui + headless，其余形态的驱动迁移是后面的活", frontend)
		}
	}

	// backend 仍然是"尚未迁到驱动面"那句：说清缺什么 + 可回滚的下一步。
	for _, frontend := range []string{"backend"} {
		message := splitFrontendNotWired(frontend).Error()
		for _, want := range []string{frontend, "缺", "owner", "-topology=mono"} {
			if !strings.Contains(message, want) {
				t.Fatalf("%s 的拒绝文案里没有 %q（D7：要说清缺什么 + 下一步）：%v", frontend, want, message)
			}
		}
	}

	// tui 在 gui 产物里的说法是"这个二进制没有 TUI"，不是"没迁到驱动面"。
	tuiMessage := errSplitTUIUnavailable().Error()
	if !strings.Contains(tuiMessage, "未包含 TUI") {
		t.Fatalf("gui 产物对 tui 的说法不对（应说清本产物没有 TUI）：%v", tuiMessage)
	}
	if strings.Contains(tuiMessage, "尚未迁到驱动面") {
		t.Fatalf("TUI 早已迁到驱动面，这句话在这里是错的：%v", tuiMessage)
	}
}

// —— 判据 2 的前一半：关键端口缺失必须拒绝启动（D7）——

func TestSplitGUIDependenciesRefusesMissingCriticalPorts(t *testing.T) {
	if _, _, err := splitGUIDependencies(DriverPorts{}, splitGUIDriverID, nil); err == nil {
		t.Fatalf("空 DriverPorts 也装配成功：关键缺失会被静默降级成「看起来跑起来了」")
	} else {
		message := err.Error()
		for _, want := range []string{"catalog", "reads", "turns", "answers", "observations", "-topology=mono"} {
			if !strings.Contains(message, want) {
				t.Fatalf("关键缺失的文案里没有 %q（要点名缺哪一格 + 下一步）：%v", want, message)
			}
		}
	}

	// 边缘格缺失**不许静默**，但也不许拒绝启动：五格关键给足、四格边缘留空。
	var reports []string
	deps, view, err := splitGUIDependencies(splitTestCriticalPorts(), splitGUIDriverID, func(message string) {
		reports = append(reports, message)
	})
	if err != nil {
		t.Fatalf("只有边缘格缺失却拒绝启动（那是把边缘当关键）：%v", err)
	}
	if deps.SessionCatalog == nil || deps.ViewSnapshot == nil || deps.SessionSubmit == nil {
		t.Fatalf("装配器交回的关键格是 nil：%+v", deps)
	}
	if view == nil {
		t.Fatalf("装配器没有交出驱动侧视图状态（选中会话/翻页窗口要靠它）")
	}
	if len(reports) != 4 {
		t.Fatalf("边缘格缺失上报了 %d 条，期望 4 条（lifecycle / orphans / residency / subagents）：%v",
			len(reports), reports)
	}
}

// —— 判据 2 的后一半 + 判据 3 + 判据 4：真板、真宿主、真驱动连接 ——

// splitEchoTurn 是**脚本回合**（唯一替身：真模型要账号与网络，与本判据无关）。
//
// 它做三件事：记下收到的输入（判据 3 的第一半）、吐一条带原文的增量（事件经宿主的
// `host.event.publish` 扇出给观察者）、正常收尾。
type splitEchoTurn struct {
	received chan string
	mu       sync.Mutex
	inputs   []string
}

func newSplitEchoTurn() *splitEchoTurn { return &splitEchoTurn{received: make(chan string, 8)} }

func (e *splitEchoTurn) RunTurn(ctx context.Context, _, turnID, input string, emit func(contracthub.HostEvent)) error {
	e.mu.Lock()
	e.inputs = append(e.inputs, input)
	e.mu.Unlock()
	select {
	case e.received <- input:
	default:
	}
	emit(contracthub.HostEvent{
		Kind:    contracthub.HostEventItemDelta,
		Payload: []byte(fmt.Sprintf(`{"turn_id":%q,"delta":%q}`, turnID, "收到："+input)),
	})
	return nil
}

func (e *splitEchoTurn) lastInput() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.inputs) == 0 {
		return ""
	}
	return e.inputs[len(e.inputs)-1]
}

func (e *splitEchoTurn) inputCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.inputs)
}

// splitGUIRig 是"真板 + 真宿主 + 真驱动连接 + 装配结果"的现场。
type splitGUIRig struct {
	stateDir string
	stores   *store.Stores
	turn     *splitEchoTurn
	attached splitGUIAttachment
}

var splitGUIPipeCounter uint64

// splitGUITestPipePath 给每条用例一根独立管道（不碰生产名，否则会把真的板顶掉）。
func splitGUITestPipePath(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		serial := atomic.AddUint64(&splitGUIPipeCounter, 1)
		return fmt.Sprintf(`\\.\pipe\seelex-split-gui-%d-%d`, os.Getpid(), serial)
	}
	return filepath.Join(t.TempDir(), "seelex-split-gui.sock")
}

// startSplitGUIRig 摆好现场：盘上一行 → 真板 → 真宿主 → 走 split+gui 的装配路径。
func startSplitGUIRig(t *testing.T) *splitGUIRig {
	t.Helper()

	stateDir := t.TempDir()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")

	allowMultiProcess := true
	hostStores, err := store.OpenStores(dataRoot, storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		t.Fatalf("打开数据根: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := hostStores.Close(); closeErr != nil {
			t.Errorf("关数据根: %v", closeErr)
		}
	})

	seed := []store.Event{{
		Seq: 1, Kind: store.EventKindUserInput, Role: "user", MessageID: "msg-1",
		Content: "盘上第一句", CreatedAt: time.Now().UTC(),
	}}
	if err := store.NewCommitWriter(hostStores.Router).WriteMessages(context.Background(), "", splitGUITestSessionID, seed); err != nil {
		t.Fatalf("写盘上会话: %v", err)
	}
	if _, err := hostStores.Router.SetSessionTitleWorkspace("", splitGUITestSessionID, "split GUI 会话"); err != nil {
		t.Fatalf("写会话标题: %v", err)
	}

	pipePath := splitGUITestPipePath(t)
	startTestHub(t, HubOptions{
		Version: "split-gui-test", Out: io.Discard,
		StateDir: stateDir, PipePath: pipePath, StorePath: storePath,
		BootID: "boot-split-gui-test", Now: time.Now,
	})

	turn := newSplitEchoTurn()
	host, err := RunHost(HostOptions{
		PipePath: pipePath, StateDir: stateDir, SessionID: splitGUITestSessionID,
		DataRoot: dataRoot, Turn: turn,
		Invocations: SessionReadInvocations(hostStores, storePath),
		Out:         io.Discard, ErrOut: io.Discard,
	})
	if err != nil {
		t.Fatalf("起宿主（sessiond）失败: %v", err)
	}
	go func() { _ = host.Serve() }()
	t.Cleanup(func() { _ = host.Shutdown("测试结束") })

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	attached, err := attachSplitGUI(ctx, SplitOptions{
		StateDir: stateDir, Version: "split-gui-test", Out: io.Discard,
	})
	if err != nil {
		t.Fatalf("split+gui 装配失败（attachSplitGUI）: %v", err)
	}
	t.Cleanup(attached.Close)

	return &splitGUIRig{stateDir: stateDir, stores: hostStores, turn: turn, attached: attached}
}

// splitGUIEventually 有界轮询（不靠固定 sleep 猜时间）。
func splitGUIEventually(t *testing.T, what string, wait func() (bool, error)) {
	t.Helper()
	deadline := time.Now().Add(45 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		ready, err := wait()
		if ready {
			return
		}
		lastErr = err
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s：45s 内没有成立（最后一次错误：%v）", what, lastErr)
}

// TestSplitGUIAssemblyListsSessionsWithoutOpeningAWindow 是判据 2：
// 装配走得通、deps 关键格齐全、`SessionCatalog` 真列得出会话——且全程没有 `gui.Run`。
func TestSplitGUIAssemblyListsSessionsWithoutOpeningAWindow(t *testing.T) {
	if testing.Short() {
		t.Skip("真进程判据（-short 跳过）")
	}
	rig := startSplitGUIRig(t)
	ctx := context.Background()

	deps := rig.attached.Deps
	if deps.SessionCatalog == nil || deps.ViewSnapshot == nil || deps.SessionSubmit == nil ||
		deps.Submission == nil || deps.Turn == nil || deps.Interaction == nil ||
		deps.Observations == nil || deps.Residency == nil {
		t.Fatalf("split+gui 的 deps 有关键格是 nil：%+v", deps)
	}
	if rig.attached.View == nil {
		t.Fatalf("装配没有交出驱动侧视图状态")
	}

	var sessions int
	splitGUIEventually(t, "session.list 列得出会话", func() (bool, error) {
		list := deps.SessionCatalog.ListSessions(ctx)
		sessions = len(list)
		for _, session := range list {
			if session.ID == splitGUITestSessionID {
				if session.Name == "" {
					return false, fmt.Errorf("会话行没有名字（板侧标题没折过来）")
				}
				return true, nil
			}
		}
		return false, nil
	})
	t.Logf("session.list → %d 条（判据：装配成功后不开窗口也能列会话）", sessions)
}

// TestSplitGUISubmitReachesTheSessiondRow 是判据 3：gui 侧 deps 发的一句话真的落到宿主，
// 并且这一轮的事件进了会话时间线（不只是"帧发出去了"）。
func TestSplitGUISubmitReachesTheSessiondRow(t *testing.T) {
	if testing.Short() {
		t.Skip("真进程判据（-short 跳过）")
	}
	rig := startSplitGUIRig(t)
	ctx := context.Background()

	const sentence = "你好，split GUI"
	if err := rig.attached.Deps.SessionSubmit.SubmitToSession(ctx, splitGUITestSessionID, sentence); err != nil {
		t.Fatalf("turn.on 提交失败: %v", err)
	}
	select {
	case received := <-rig.turn.received:
		if received != sentence {
			t.Fatalf("宿主收到的原文是 %q，期望 %q", received, sentence)
		}
	case <-time.After(45 * time.Second):
		t.Fatalf("45s 内宿主没有收到这一轮（输入没跨过板子）：最后输入 %q", rig.turn.lastInput())
	}

	// 事件侧：宿主产出的那一轮回执必须能在会话事件时间线里查到（真的落到了会话行）。
	splitGUIEventually(t, "会话事件时间线里查得到这一轮", func() (bool, error) {
		entries, err := rig.stores.Router.ReadFrameworkEventsWorkspace(context.Background(), "", splitGUITestSessionID)
		if err != nil {
			return false, err
		}
		for _, entry := range entries {
			if strings.Contains(string(entry.Payload), sentence) {
				return true, nil
			}
		}
		return false, nil
	})
}

// TestSplitGUIResumeThenContinueMultipleTurns 钉住真实用户路径：
// session.resume -> conversation.chat -> 同一 sessiond 连续第二轮。
func TestSplitGUIResumeThenContinueMultipleTurns(t *testing.T) {
	if testing.Short() {
		t.Skip("真进程判据（-short 跳过）")
	}
	rig := startSplitGUIRig(t)
	ctx := context.Background()

	if err := rig.attached.Deps.Resume.Resume(ctx, splitGUITestSessionID); err != nil {
		t.Fatalf("session.resume: %v", err)
	}
	for _, sentence := range []string{"恢复后的第一问", "同一会话的第二问", "同一会话的第三问"} {
		if err := rig.attached.Deps.SessionSubmit.SubmitToSession(ctx, splitGUITestSessionID, sentence); err != nil {
			t.Fatalf("conversation.chat(%q): %v", sentence, err)
		}
		select {
		case received := <-rig.turn.received:
			if received != sentence {
				t.Fatalf("宿主收到 %q，期望 %q", received, sentence)
			}
		case <-time.After(45 * time.Second):
			t.Fatalf("45s 内宿主没有收到 %q；已完成输入=%d last=%q",
				sentence, rig.turn.inputCount(), rig.turn.lastInput())
		}
	}
	if got := rig.turn.inputCount(); got != 3 {
		t.Fatalf("同一 sessiond 连续回合数=%d，期望 3", got)
	}

	splitGUIEventually(t, "三轮都进入 sessiond 框架时间线", func() (bool, error) {
		entries, err := rig.stores.Router.ReadFrameworkEventsWorkspace(context.Background(), "", splitGUITestSessionID)
		if err != nil {
			return false, err
		}
		starts := 0
		completed := 0
		for _, entry := range entries {
			kind := string(entry.Payload)
			if strings.Contains(kind, `"kind":"turn.started"`) {
				starts++
			}
			if strings.Contains(kind, `"kind":"turn.completed"`) {
				completed++
			}
		}
		return starts == 3 && completed == 3, nil
	})
}

// TestSplitGUIDualObserversSurviveOneClose 是判据 4（用户那句话为真的条件）：
// **同一个板上同时挂 TUI 驱动与 gui 侧观察者**，两个都收得到事件；关掉 gui 那条，
// TUI 不断线、会话还在。
func TestSplitGUIDualObserversSurviveOneClose(t *testing.T) {
	if testing.Short() {
		t.Skip("真进程判据（-short 跳过）")
	}
	rig := startSplitGUIRig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// TUI 那一条：与 `attachSplitTUI` 同一份装配（折端口 → tui.DriverDependencies），
	// 只是不开终端循环——它是 TUI 前端按键真正落到的那个对象。
	tuiClient, err := DialDriver(ctx, DriverDialOptions{
		StateDir: rig.stateDir, DriverID: "seelex-tui", Kind: "tui", Out: io.Discard,
	})
	if err != nil {
		t.Fatalf("TUI 侧拨号失败: %v", err)
	}
	t.Cleanup(func() { _ = tuiClient.Close() })
	tuiDeps, tuiHub, err := splitTUIDependencies(DriverPortsFromClient(tuiClient), SplitOptions{Out: io.Discard})
	if err != nil {
		t.Fatalf("splitTUIDependencies: %v", err)
	}
	tuiHub.Select(splitGUITestSessionID)
	_ = tuiDeps
	tuiEvents := tuiHub.Subscribe(64)
	if tuiEvents.Events == nil {
		t.Fatalf("TUI 侧没有拿到事件通道（observer.register 失败）")
	}

	// gui 那一条：装配器交出的 deps 的 `Observations` 就是 GUI 的事件管道（W2）。
	guiPushes, err := rig.attached.Deps.Observations.Observe(ctx, port.ObservationOptions{
		ObserverID: "seelex-gui", DriverID: "seelex-gui", Kind: "gui", QueueCap: 64,
	})
	if err != nil {
		t.Fatalf("gui 侧 observer.register 失败: %v", err)
	}
	drainUntilSynced(t, guiPushes)

	// 第一句：两个观察者都必须收到这一轮的事件。
	if err := tuiHub.Submit(ctx, "第一句：两个都在听"); err != nil {
		t.Fatalf("TUI 侧 turn.on 失败: %v", err)
	}
	waitSplitGUIEvent(t, "TUI 侧收到第一轮事件", tuiEvents)
	waitSplitGUIPush(t, "gui 侧收到第一轮事件", guiPushes)

	// 关掉 gui 那条连接：TUI 不许跟着断，会话也不许消失。
	rig.attached.Close()

	if secondErr := tuiHub.Submit(ctx, "第二句：gui 已经走了"); secondErr != nil {
		t.Fatalf("gui 断开后 TUI 侧 turn.on 失败（不该跟着断线）: %v", secondErr)
	}
	waitSplitGUIEvent(t, "TUI 侧收到第二轮事件", tuiEvents)

	snapshot, err := tuiHub.Snapshot(ctx)
	if err != nil {
		t.Fatalf("gui 断开后 TUI 取不到快照（会话必须还在）: %v", err)
	}
	if snapshot.Session.ID != splitGUITestSessionID {
		t.Fatalf("会话不见了：快照 session=%q，期望 %q", snapshot.Session.ID, splitGUITestSessionID)
	}
	if len(snapshot.Conversation) == 0 {
		t.Fatalf("会话还在但一行都没有：%+v", snapshot.Conversation)
	}
}

// waitSplitGUIEvent 等 TUI 侧（event.Subscription）收到一条事件。
func waitSplitGUIEvent(t *testing.T, what string, subscription event.Subscription) {
	t.Helper()
	deadline := time.After(45 * time.Second)
	for {
		select {
		case one, ok := <-subscription.Events:
			if !ok {
				t.Fatalf("%s：事件通道被关闭", what)
			}
			// 只认**宿主事件**（`hub.synced` / `hub.replay` 这类板级帧不算：
			// 它们连上就有，拿它们当"收到了事件"等于判据空转）。
			if strings.HasPrefix(string(one.Kind), "hub.") || one.Kind == "" {
				continue
			}
			return
		case <-deadline:
			t.Fatalf("%s：45s 内没有事件（双观察者没挂上同一块板）", what)
		}
	}
}

// waitSplitGUIPush 等 gui 侧（port.Observations 的推送通道）收到一条事件帧。
func waitSplitGUIPush(t *testing.T, what string, pushes <-chan port.Push) {
	t.Helper()
	deadline := time.After(45 * time.Second)
	for {
		select {
		case push, ok := <-pushes:
			if !ok {
				t.Fatalf("%s：推送通道被关闭", what)
			}
			// 同上：只认宿主事件帧。
			if _, isHostEvent := push.HostEvent(); !isHostEvent {
				continue
			}
			return
		case <-deadline:
			t.Fatalf("%s：45s 内没有事件帧（双观察者没挂上同一块板）", what)
		}
	}
}

// —— 判据 2 前一半用的假端口（只给关键五格，边缘四格故意留空）——

type splitTestCatalog struct{ sessions []port.SessionSummary }

func (c splitTestCatalog) ListSessions(context.Context) ([]port.SessionSummary, error) {
	return c.sessions, nil
}

type splitTestReads struct{}

func (splitTestReads) Snapshot(context.Context, string, int) (port.Snapshot, error) {
	return port.Snapshot{}, nil
}

func (splitTestReads) History(context.Context, string, uint64, int) (port.HistoryPage, error) {
	return port.HistoryPage{}, nil
}

type splitTestTurns struct{}

func (splitTestTurns) StartTurn(context.Context, port.TurnRequest) (port.TurnReceipt, error) {
	return port.TurnReceipt{Accepted: true}, nil
}

func (splitTestTurns) StopTurn(context.Context, port.StopRequest) (port.StopReceipt, error) {
	return port.StopReceipt{Accepted: true}, nil
}

type splitTestAnswers struct{}

func (splitTestAnswers) AnswerInteraction(context.Context, port.AnswerRequest) (port.AnswerReceipt, error) {
	return port.AnswerReceipt{Accepted: true}, nil
}

type splitTestObservations struct{}

func (splitTestObservations) Observe(context.Context, port.ObservationOptions) (<-chan port.Push, error) {
	return make(chan port.Push), nil
}

func (splitTestObservations) Ack(context.Context, map[string]uint64) error { return nil }

// splitTestCriticalPorts 只交关键五格：边缘四格缺失时必须"上报但不拒绝"。
func splitTestCriticalPorts() DriverPorts {
	return DriverPorts{
		Catalog: splitTestCatalog{sessions: []port.SessionSummary{{
			SessionID: "sess-fake", Title: "假会话", UpdatedAt: time.Now().UTC(),
		}}},
		Reads:        splitTestReads{},
		Turns:        splitTestTurns{},
		Answers:      splitTestAnswers{},
		Observations: splitTestObservations{},
	}
}

// 编译期断言：假端口真的满足那些接口（写错一个方法名就该在这里红，而不是在装配期）。
var (
	_ port.Catalog      = splitTestCatalog{}
	_ port.Reads        = splitTestReads{}
	_ port.Turns        = splitTestTurns{}
	_ port.Answers      = splitTestAnswers{}
	_ port.Observations = splitTestObservations{}
)
