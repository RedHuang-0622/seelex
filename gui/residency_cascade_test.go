package gui

// residency_cascade_test.go —— P2 的关窗/退出判据（R3 / R6）。
//
// 三条不变量（本文件逐条钉住）：
//  1. **关窗恒隐藏**：`OnBeforeClose` 永远不入收尾，永远不接级联——托盘在不在都一样；
//  2. **托盘"退出"是唯一级联入口**：它必须先 `Residency.Shutdown(drain, 8s)`，再走
//     本进程收尾；连点两次也只级联一次；
//  3. **无托盘时的退出按钮走同一个入口**（R6）：`Bridge.QuitSeelex` → 同一个
//     `trayMenu.Quit`，不是第二条退出语义。

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/driver/port"
)

// fakeResidency 记录"整台机器收工"被调用的次数与参数。
type fakeResidency struct {
	mu       sync.Mutex
	calls    int
	lastReq  port.ShutdownRequest
	receipt  port.ShutdownReceipt
	err      error
	callTime time.Time
}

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
	swapStderr(t, &logged)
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

// swapStderr 在用例期间把级联诊断改到缓冲，结束时还原。
func swapStderr(t *testing.T, buffer *lockedBuffer) {
	t.Helper()
	previous := ioStderr
	ioStderr = buffer
	t.Cleanup(func() { ioStderr = previous })
}
