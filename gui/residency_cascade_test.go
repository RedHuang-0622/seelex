package gui

// residency_cascade_test.go —— P2 的关窗/退出判据（R3 / R6）。
//
// 三条不变量（本文件逐条钉住）：
//  1. **关窗恒隐藏**：`OnBeforeClose` 永远不入收尾，永远不接级联——托盘在不在都一样；
//  2. **全局退出**必须先 `Residency.Shutdown(drain, 8s, wait=true)`，再走本进程收尾；
//     连点两次也只级联一次；`关闭当前前端` 只调用 `Residency.CloseFrontend`；
//  3. **无托盘时的退出按钮走同一个入口**（R6）：`Bridge.QuitSeelex` → 同一个
//     `trayMenu.Quit`，不是第二条退出语义。

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/driver/port"
)

// fakeResidency 记录"整台机器收工"被调用的次数与参数。
type fakeResidency struct {
	mu         sync.Mutex
	calls      int
	closeCalls int
	lastReq    port.ShutdownRequest
	receipt    port.ShutdownReceipt
	err        error
	closeErr   error
	callTime   time.Time
}

type closeCurrentTurn struct{}

func (*closeCurrentTurn) BeginGracefulShutdown(context.Context) {}
func (*closeCurrentTurn) AnyChatRunning(context.Context) bool   { return false }
func (*closeCurrentTurn) CancelAllChats(context.Context)        {}
func (*closeCurrentTurn) CancelChat(context.Context, string) (bool, error) {
	return false, nil
}
func (*closeCurrentTurn) WaitForIdle(context.Context) error { return nil }

func (fake *fakeResidency) Shutdown(_ context.Context, request port.ShutdownRequest) (port.ShutdownReceipt, error) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.calls++
	fake.lastReq = request
	fake.callTime = time.Now()
	if fake.receipt.Mode == "" {
		fake.receipt = port.ShutdownReceipt{Accepted: true, Hosts: []string{"s-1"}, Mode: request.Mode}
	}
	return fake.receipt, fake.err
}

func (fake *fakeResidency) CloseFrontend(context.Context) (port.FrontendCloseReceipt, error) {
	fake.mu.Lock()
	fake.closeCalls++
	closeErr := fake.closeErr
	fake.mu.Unlock()
	if closeErr != nil {
		return port.FrontendCloseReceipt{}, closeErr
	}
	return port.FrontendCloseReceipt{Accepted: true, FrontendID: "gui", PID: 123}, nil
}

func TestCloseCurrentFrontendDoesNotShutdownSessiondOrHub(t *testing.T) {
	fake := &fakeResidency{}
	quit := make(chan struct{}, 1)
	coordinator := newCloseCoordinator(&closeCurrentTurn{}, func() { quit <- struct{}{} })
	coordinator.attachResidency(fake)
	coordinator.CloseCurrentFrontend()
	fake.mu.Lock()
	shutdownCalls, closeCalls := fake.calls, fake.closeCalls
	fake.mu.Unlock()
	if shutdownCalls != 0 || closeCalls != 1 {
		t.Fatalf("shutdownCalls=%d closeCalls=%d", shutdownCalls, closeCalls)
	}
	select {
	case <-quit:
		t.Fatal("hub-managed close must let hub kill the process, not immediately run global quit")
	default:
	}
}

func TestCloseCurrentFrontendFailureNeverFallsBackToGlobalQuit(t *testing.T) {
	fake := &fakeResidency{closeErr: errors.New("hub unavailable")}
	quit := make(chan struct{}, 1)
	coordinator := newCloseCoordinator(&closeCurrentTurn{}, func() { quit <- struct{}{} })
	coordinator.attachResidency(fake)

	coordinator.CloseCurrentFrontend()
	fake.mu.Lock()
	shutdownCalls, closeCalls := fake.calls, fake.closeCalls
	fake.mu.Unlock()
	if shutdownCalls != 0 || closeCalls != 1 {
		t.Fatalf("shutdownCalls=%d closeCalls=%d；hub RPC 失败不得改走全局退出", shutdownCalls, closeCalls)
	}
	select {
	case <-quit:
		// The local frontend process still closes; what matters is that no
		// board.shutdown / sessiond cascade was issued first.
	default:
		t.Fatal("hub RPC 失败后当前前端仍应本地收口")
	}
}

func (fake *fakeResidency) snapshot() (int, port.ShutdownRequest) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return fake.calls, fake.lastReq
}

// TestTrayQuitCascadesBeforeLocalQuit —— R3：托盘"退出"必须先级联，再收本进程。
func TestTrayQuitCascadesBeforeLocalQuit(t *testing.T) {
	t.Parallel()
	fake := newCloseFakeApplication(false)
	window := newFakeWindow(true)
	residency := &fakeResidency{}
	quit := make(chan time.Time, 1)
	coordinator := newCloseCoordinator(fake, func() { quit <- time.Now() })
	coordinator.attachWindow(window)
	coordinator.attachResidency(residency)

	newTrayMenu(window, coordinator).Quit()
	select {
	case quitAt := <-quit:
		calls, request := residency.snapshot()
		if calls != 1 {
			t.Fatalf("托盘退出必须恰好级联一次（calls=%d）", calls)
		}
		if request.Mode != port.ShutdownDrain {
			t.Fatalf("级联口径 = %q，want %q（人点退出要的是「先让宿主收尾」）", request.Mode, port.ShutdownDrain)
		}
		if request.Timeout != cascadeTimeout {
			t.Fatalf("级联预算 = %s，want %s", request.Timeout, cascadeTimeout)
		}
		if !request.Wait {
			t.Fatal("全局退出必须等 sessiond 收完再关闭 frontend")
		}
		residency.mu.Lock()
		cascadeAt := residency.callTime
		residency.mu.Unlock()
		if cascadeAt.After(quitAt) {
			t.Fatal("本进程先退了、级联才发：顺序反了（宿主那侧的收尾就没人等）")
		}
	case <-time.After(time.Second):
		t.Fatal("托盘退出没有完成收尾")
	}
}

// TestCloseNeverCascades —— R3 的反面：关窗**不许**碰级联（托盘在不在都一样）。
func TestCloseNeverCascades(t *testing.T) {
	t.Parallel()
	for _, trayActive := range []bool{true, false} {
		fake := newCloseFakeApplication(true)
		window := newFakeWindow(trayActive)
		residency := &fakeResidency{}
		quit := make(chan struct{}, 1)
		coordinator := newCloseCoordinator(fake, func() { quit <- struct{}{} })
		coordinator.attachWindow(window)
		coordinator.attachResidency(residency)

		if !coordinator.BeforeClose() {
			t.Fatalf("tray=%v：关窗必须被拦下（只隐藏）", trayActive)
		}
		if calls, _ := residency.snapshot(); calls != 0 {
			t.Fatalf("tray=%v：关窗触发了 %d 次级联——关窗只影响前端，不许碰任何收尾", trayActive, calls)
		}
		select {
		case <-quit:
			t.Fatalf("tray=%v：关窗把进程退了", trayActive)
		default:
		}
	}
}

// TestTrayQuitCascadesOnlyOnce —— 连点"退出"只级联一次（人急了会连着点）。
func TestTrayQuitCascadesOnlyOnce(t *testing.T) {
	t.Parallel()
	fake := newCloseFakeApplication(true) // 有活会话：第一次退出会停在"等 idle"
	window := newFakeWindow(true)
	residency := &fakeResidency{}
	coordinator := newCloseCoordinator(fake, nil)
	coordinator.attachWindow(window)
	coordinator.attachResidency(residency)

	go coordinator.QuitFromTray()
	select {
	case <-fake.waitStarted:
	case <-time.After(time.Second):
		t.Fatal("托盘退出没有进入等 idle")
	}
	coordinator.QuitFromTray() // 第二次点击
	if calls, _ := residency.snapshot(); calls != 1 {
		t.Fatalf("连点两次退出级联了 %d 次，want 1（同一批宿主不该收到两套指令）", calls)
	}
	close(fake.idle)
}

// TestTrayQuitSurvivesResidencyFailure —— 板子收不到命令不阻断本进程退出，
// 但必须留痕（否则人会以为「点了就都收了」）。
func TestTrayQuitSurvivesResidencyFailure(t *testing.T) {
	t.Parallel()
	fake := newCloseFakeApplication(false)
	window := newFakeWindow(true)
	residency := &fakeResidency{err: errors.New("板子没在跑")}
	quit := make(chan struct{}, 1)
	coordinator := newCloseCoordinator(fake, func() { quit <- struct{}{} })
	coordinator.attachWindow(window)
	coordinator.attachResidency(residency)

	var logged lockedBuffer
	// 落点装在这一个 coordinator 上（不换全局 os.Stderr）：级联诊断的读者可能是
	// 后台协程，换全局就等于把还原时机交给调度器（m8 那条 -race 的成因）。
	coordinator.setDiagnostics(&logged)
	newTrayMenu(window, coordinator).Quit()
	select {
	case <-quit:
	case <-time.After(time.Second):
		t.Fatal("级联失败不该阻断本进程退出（板子可能本来就不在）")
	}
	if !logged.contains("级联收尾没发出去") {
		t.Fatalf("级联失败没有留痕：%q", logged.String())
	}
}

// TestBridgeQuitSeelexUsesTrayEntry —— R6：无托盘时窗口内"退出 Seelex"按钮
// 走**同一个**入口（不是第二条退出语义）。
func TestBridgeQuitSeelexUsesTrayEntry(t *testing.T) {
	t.Parallel()
	fake := newCloseFakeApplication(false)
	window := newFakeWindow(false) // 托盘没起来
	residency := &fakeResidency{}
	quit := make(chan struct{}, 1)
	coordinator := newCloseCoordinator(fake, func() { quit <- struct{}{} })
	coordinator.attachWindow(window)
	coordinator.attachResidency(residency)

	bridge, err := NewBridge(fake.deps(), Options{})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	bridge.SetQuitHandler(newTrayMenu(window, coordinator).Quit)
	if err := bridge.QuitSeelex(); err != nil {
		t.Fatalf("Bridge.QuitSeelex: %v", err)
	}
	select {
	case <-quit:
	case <-time.After(time.Second):
		t.Fatal("窗口内退出按钮没有走收尾（托盘起不来时程序就真藏死了）")
	}
	if calls, request := residency.snapshot(); calls != 1 || request.Mode != port.ShutdownDrain {
		t.Fatalf("窗口内退出没有走同一入口：calls=%d mode=%q", calls, request.Mode)
	}
}

// TestBridgeQuitSeelexWithoutHandlerIsExplicit —— 没接退出口时显式报错（装配缺陷）。
func TestBridgeQuitSeelexWithoutHandlerIsExplicit(t *testing.T) {
	t.Parallel()
	fake := newCloseFakeApplication(false)
	bridge, err := NewBridge(fake.deps(), Options{})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	if err := bridge.QuitSeelex(); err == nil {
		t.Fatal("没接退出口时 QuitSeelex 必须显式报错，不许静默成功")
	}
}

// lockedBuffer 是并发安全的缓冲（级联诊断可能从其它 goroutine 写）。
type lockedBuffer struct {
	mu   sync.Mutex
	data []byte
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data = append(b.data, p...)
	return len(p), nil
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.data)
}

func (b *lockedBuffer) contains(sub string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Contains(string(b.data), sub)
}

// TestCloseCoordinatorDiagnosticsDefaultToStderr —— 落点的缺省值必须还是
// os.Stderr：注入只是把"写到哪"变成装配输入，生产形态一个字都不许变。
func TestCloseCoordinatorDiagnosticsDefaultToStderr(t *testing.T) {
	t.Parallel()
	coordinator := newCloseCoordinator(newCloseFakeApplication(false), nil)
	if got := coordinator.diagnostics(); got != io.Writer(os.Stderr) {
		t.Fatalf("级联诊断缺省落点 = %v，want os.Stderr", got)
	}
	// 零值 coordinator（没走构造函数的路径）同样等价于 os.Stderr：诊断不许写丢。
	bare := &closeCoordinator{}
	if got := bare.diagnostics(); got != io.Writer(os.Stderr) {
		t.Fatalf("零值 coordinator 的级联诊断落点 = %v，want os.Stderr", got)
	}
}

// TestCloseCoordinatorDiagnosticsArePerCoordinator —— 落点是**实例字段**：
// 换掉一个不影响另一个（并行用例各写各的缓冲，谁也抢不到谁）。
func TestCloseCoordinatorDiagnosticsArePerCoordinator(t *testing.T) {
	t.Parallel()
	var logged lockedBuffer
	swapped := newCloseCoordinator(newCloseFakeApplication(false), nil)
	swapped.setDiagnostics(&logged)
	other := newCloseCoordinator(newCloseFakeApplication(false), nil)
	if got := swapped.diagnostics(); got != io.Writer(&logged) {
		t.Fatalf("装好落点的 coordinator 读回 = %v，want 注入的缓冲", got)
	}
	if got := other.diagnostics(); got != io.Writer(os.Stderr) {
		t.Fatalf("另一个 coordinator 的落点被带跑了：%v，want os.Stderr", got)
	}
}
