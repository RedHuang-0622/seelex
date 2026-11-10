//go:build gui

package boot

// split_frontend_gui_test.go —— wi-m9-gui-split 的真板真宿主判据。
//
// 放行面与关键端口分级的**单元**判据随 M1（docs/2026-11-10-gui-slimming/plan.md）
// 迁入 entry 包（boot/frontendapp/entry/split_frontend_gui_test.go，随被测符号归位；
// 原先留在 boot 时这些未导出符号在 gui 标签下本来就编译不过——本文件在 M1 之前
// 从未真正运行过）。
//
// 这里保留需要 boot 测试现场（startTestHub / RunHost / drainUntilSynced）的真板
// 判据，三条：
//
//	1. 装配成功且**不开窗口**：走导出面 `entry.SplitAttachGUI`（真板 + 真驱动连接 +
//	   真装配器），断言 deps 不是 nil、关键格都在、`SessionCatalog` 真列得出会话——
//	   全程不调 `gui.Run`（桌面纪律：判据里不许弹窗）；
//	2. 跨进程真证据：真 hub + 真宿主，提交真的落到宿主的回合入口（echo 回执原文）；
//	3. **双观察者**：同一块板上两条观察链路，都收得到宿主扇出的事件；关掉 gui 主
//	   连接，另一条不断线、会话还在（原 TUI 观察者在决议 2026-11-10 后改为第二个
//	   通用驱动观察者——gui 产物不再装 TUI）。
//
// 提交为什么走 turn.on 端口而不是 GUI deps 的 `SessionSubmit`：后者在 Conversation
// 端口在线时优先走 `conversation.chat`，那个 owner 方法需要完整引擎装配（rig 不带
// 引擎——split 的全部意义就是前端进程里没有引擎）。rig 用同一块板上的原始端口
// （`DriverPortsFromClient` 的 `SessionSubmitter` 直投 `turn.on`）证跨板机制；
// GUI 提交链路的 owner 路径（conversation.chat）由携带真 sessiond 的进程级用例覆盖。
// 宿主回合事实的证据是 echo 回执原文 + 宿主扇出的事件帧（rig 宿主不持久化框架
// 时间线，那份断言属于 sessiondapp/store 的持久化用例）。

import (
	"bytes"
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

	frontendentry "github.com/RedHuang-0622/seelex/boot/frontendapp/entry"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

const splitGUITestSessionID = "sess-split-gui"

// splitEchoTurn 是**脚本回合**（唯一替身：真模型要账号与网络，与本判据无关）。
//
// 它做三件事：记下收到的输入（判据 2 的第一半）、吐一条带原文的增量（事件经宿主的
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
//
// rawPorts 是同板上的原始端口链路：提交判据走它的 `SessionSubmitter`（turn.on），
// 双观察者判据把它当第二观察者用。
type splitGUIRig struct {
	stateDir string
	stores   *store.Stores
	turn     *splitEchoTurn
	attached frontendentry.GUIAttachment
	raw      *hubclient.Client
	rawPorts DriverPorts
	events   <-chan port.Push
	hubLog   *bytes.Buffer
	hostErr  *bytes.Buffer
}

// dumpLog 把板与宿主的诊断输出落到测试日志（失败排查用；正常路径输出为空）。
func (r *splitGUIRig) dumpLog(t *testing.T) {
	t.Helper()
	if r.hubLog.Len() > 0 {
		t.Logf("── hub log ──\n%s", r.hubLog.String())
	}
	if r.hostErr.Len() > 0 {
		t.Logf("── host stderr ──\n%s", r.hostErr.String())
	}
}

// submit 用带回执提交面投一句，并**等这一轮真正收尾**（turn.completed）。
//
// 两个坑都在协议的受理语义里：
//  1. client_msg_id 必须每条不同——遗留静态回退键会把第二条当成第一条的重放吞掉；
//  2. 回执 accepted 只表示"板受理了"（D16）；宿主 busy 的拒收是**异步 Notice**，
//     板不排队、不报错。echo 通道发的是"回合开始"信号（输入进回合入口即发），
//     拿到它就投下一发会撞上宿主还在收尾上一轮。所以这里以
//     `turn.completed`（对上 receipt 的 turn_id）作为"可以投下一发"的唯一信号。
func (r *splitGUIRig) submit(t *testing.T, ctx context.Context, sentence string) {
	t.Helper()
	receipt, err := r.raw.SubmitToSessionWithImagesReceipt(ctx, splitGUITestSessionID, sentence, nil, sentence)
	if err != nil {
		t.Fatalf("turn.on 提交失败: %v", err)
	}
	if !receipt.Accepted {
		t.Fatalf("turn.on 回执未受理（state=%q turn=%q queued=%v）：%+v",
			receipt.State, receipt.TurnID, receipt.Queued, receipt)
	}
	deadline := time.After(45 * time.Second)
	for {
		select {
		case push, ok := <-r.events:
			if !ok {
				t.Fatalf("事件通道被关闭（等 turn=%q 的 turn.completed）", receipt.TurnID)
			}
			event, isHostEvent := push.HostEvent()
			if !isHostEvent || event.Kind != contracthub.HostEventTurnCompleted {
				continue
			}
			if strings.Contains(string(event.Payload), receipt.TurnID) {
				return
			}
		case <-deadline:
			r.dumpLog(t)
			t.Fatalf("45s 内没有等到 turn=%q 的 turn.completed（句子 %q）", receipt.TurnID, sentence)
		}
	}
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
	var hubLog, hostErr bytes.Buffer
	startTestHub(t, HubOptions{
		Version: "split-gui-test", Out: &hubLog,
		StateDir: stateDir, PipePath: pipePath, StorePath: storePath,
		BootID: "boot-split-gui-test", Now: time.Now,
	})

	turn := newSplitEchoTurn()
	host, err := RunHost(HostOptions{
		PipePath: pipePath, StateDir: stateDir, SessionID: splitGUITestSessionID,
		DataRoot: dataRoot, Turn: turn,
		Invocations: SessionReadInvocations(hostStores, storePath),
		Out:         io.Discard, ErrOut: &hostErr,
	})
	if err != nil {
		t.Fatalf("起宿主（sessiond）失败: %v", err)
	}
	go func() { _ = host.Serve() }()
	t.Cleanup(func() { _ = host.Shutdown("测试结束") })

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	attached, err := frontendentry.SplitAttachGUI(ctx, SplitOptions{
		StateDir: stateDir, PipePath: pipePath, Version: "split-gui-test", Out: io.Discard,
	})
	if err != nil {
		t.Fatalf("split+gui 装配失败（SplitAttachGUI）: %v", err)
	}
	t.Cleanup(attached.Close)

	raw, err := DialDriver(ctx, DriverDialOptions{
		StateDir: stateDir, PipePath: pipePath, DriverID: "seelex-gui-raw", Kind: "gui", Out: io.Discard,
	})
	if err != nil {
		t.Fatalf("raw 端口链路拨号失败: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	rawPorts := DriverPortsFromClient(raw)
	events, err := rawPorts.Observations.Observe(ctx, port.ObservationOptions{
		ObserverID: "seelex-gui-raw", DriverID: "seelex-gui-raw", Kind: "gui", QueueCap: 256,
	})
	if err != nil {
		t.Fatalf("raw 链路 observer.register 失败: %v", err)
	}

	return &splitGUIRig{
		stateDir: stateDir, stores: hostStores, turn: turn,
		attached: attached, raw: raw, rawPorts: rawPorts, events: events,
		hubLog: &hubLog, hostErr: &hostErr,
	}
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

// TestSplitGUIAssemblyListsSessionsWithoutOpeningAWindow 是判据 1：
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

// TestSplitGUISubmitReachesTheSessiondRow 是判据 2：提交真的落到宿主的回合入口
// （echo 收到原文），不只是"帧发出去了"。
func TestSplitGUISubmitReachesTheSessiondRow(t *testing.T) {
	if testing.Short() {
		t.Skip("真进程判据（-short 跳过）")
	}
	rig := startSplitGUIRig(t)
	ctx := context.Background()

	const sentence = "你好，split GUI"
	rig.submit(t, ctx, sentence)
	select {
	case received := <-rig.turn.received:
		if received != sentence {
			t.Fatalf("宿主收到的原文是 %q，期望 %q", received, sentence)
		}
	case <-time.After(45 * time.Second):
		t.Fatalf("45s 内宿主没有收到这一轮（输入没跨过板子）：最后输入 %q", rig.turn.lastInput())
	}
}

// TestSplitGUIResumeThenContinueMultipleTurns 钉住真实用户路径：
// session.resume -> 连续三轮、轮轮到达同一宿主。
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
		rig.submit(t, ctx, sentence)
		select {
		case received := <-rig.turn.received:
			if received != sentence {
				t.Fatalf("宿主收到 %q，期望 %q", received, sentence)
			}
		case <-time.After(45 * time.Second):
			rig.dumpLog(t)
			t.Fatalf("45s 内宿主没有收到 %q；已完成输入=%d last=%q",
				sentence, rig.turn.inputCount(), rig.turn.lastInput())
		}
	}
	if got := rig.turn.inputCount(); got != 3 {
		t.Fatalf("同一 sessiond 连续回合数=%d，期望 3", got)
	}
}

// TestSplitGUIDualObserversSurviveOneClose 是判据 3（用户那句话为真的条件）：
// **同一个板上同时挂两条观察链路**，两个都收得到宿主扇出的事件；关掉 gui 主连接
// 那条，另一条不断线、会话还在。
func TestSplitGUIDualObserversSurviveOneClose(t *testing.T) {
	if testing.Short() {
		t.Skip("真进程判据（-short 跳过）")
	}
	rig := startSplitGUIRig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 第二条观察链路：独立驱动连接（hubclient 每连接只允许一个观察者；rig 的
	// raw 链路已被"等 turn.completed"占用，这里另拨一条）。
	second, err := DialDriver(ctx, DriverDialOptions{
		StateDir: rig.stateDir, DriverID: "seelex-gui-2", Kind: "gui", Out: io.Discard,
	})
	if err != nil {
		t.Fatalf("第二观察者拨号失败: %v", err)
	}
	t.Cleanup(func() { _ = second.Close() })
	secondPushes, err := DriverPortsFromClient(second).Observations.Observe(ctx, port.ObservationOptions{
		ObserverID: "seelex-gui-2", DriverID: "seelex-gui-2", Kind: "gui", QueueCap: 64,
	})
	if err != nil {
		t.Fatalf("第二观察者 observer.register 失败: %v", err)
	}
	drainUntilSynced(t, secondPushes)

	// gui 那一条：装配器交出的 deps 的 `Observations` 就是 GUI 的事件管道（W2）。
	guiPushes, err := rig.attached.Deps.Observations.Observe(ctx, port.ObservationOptions{
		ObserverID: "seelex-gui", DriverID: "seelex-gui", Kind: "gui", QueueCap: 64,
	})
	if err != nil {
		t.Fatalf("gui 侧 observer.register 失败: %v", err)
	}
	drainUntilSynced(t, guiPushes)

	// 第一句：提交后两个观察者都必须收到宿主扇出的事件帧。
	rig.submit(t, ctx, "第一句：两个都在听")
	waitSplitGUIPush(t, "第二观察者收到第一轮事件", secondPushes)
	waitSplitGUIPush(t, "gui 侧收到第一轮事件", guiPushes)

	// 关掉 gui 主连接：第二观察者不许跟着断，会话也不许消失。
	rig.attached.Close()

	rig.submit(t, ctx, "第二句：gui 已经走了")
	waitSplitGUIPush(t, "第二观察者收到第二轮事件", secondPushes)

	snapshot, err := rig.rawPorts.Reads.Snapshot(ctx, splitGUITestSessionID, 0)
	if err != nil {
		t.Fatalf("gui 断开后第二观察者取不到快照（会话必须还在）: %v", err)
	}
	if snapshot.SessionID != splitGUITestSessionID {
		t.Fatalf("会话不见了：快照 session=%q，期望 %q", snapshot.SessionID, splitGUITestSessionID)
	}
	if len(snapshot.Rows) == 0 {
		t.Fatalf("会话还在但一行都没有：%+v", snapshot.Rows)
	}
}

// waitSplitGUIPush 等一条观察链路（port.Observations 的推送通道）收到一条事件帧。
func waitSplitGUIPush(t *testing.T, what string, pushes <-chan port.Push) {
	t.Helper()
	deadline := time.After(45 * time.Second)
	for {
		select {
		case push, ok := <-pushes:
			if !ok {
				t.Fatalf("%s：推送通道被关闭", what)
			}
			// 只认**宿主事件帧**（`hub.synced` / `hub.replay` 这类板级帧不算：
			// 它们连上就有，拿它们当"收到了事件"等于判据空转）。
			if _, isHostEvent := push.HostEvent(); !isHostEvent {
				continue
			}
			return
		case <-deadline:
			t.Fatalf("%s：45s 内没有事件帧（双观察者没挂上同一块板）", what)
		}
	}
}
