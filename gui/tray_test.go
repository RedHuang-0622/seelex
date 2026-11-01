package gui

// tray_test.go 是 wi-p4-gui-tray 关窗语义的判据（不需要窗口，也不需要托盘）：
//
//  1. 托盘在 + 无活会话：关窗 → **隐藏**，进程不退、输入不被永久拒绝；
//  2. 托盘在 + 有活会话：关窗 → 隐藏 + 走既有 "等 idle → 退出"（超时才取消，不硬杀）；
//  3. 托盘"退出"：唯一的真退出口，且与关窗共用同一段收尾；
//  4. 托盘没起来：关窗回到旧语义（关窗即退出），不会出现"藏起来叫不出"的进程；
//  5. 菜单动作只有两个：显示窗口、退出。

import (
	"sync"
	"testing"
	"time"
)

// fakeWindow 记录窗口可见性与托盘状态（并充当"托盘是否在"的开关）。
type fakeWindow struct {
	mu       sync.Mutex
	hidden   int
	shown    int
	statuses []string
	tray     bool
}

func newFakeWindow(tray bool) *fakeWindow { return &fakeWindow{tray: tray} }

func (w *fakeWindow) Hide() {
	w.mu.Lock()
	w.hidden++
	w.mu.Unlock()
}

func (w *fakeWindow) Show() {
	w.mu.Lock()
	w.shown++
	w.mu.Unlock()
}

func (w *fakeWindow) TrayActive() bool { return w.tray }

func (w *fakeWindow) SetStatus(status string) {
	w.mu.Lock()
	w.statuses = append(w.statuses, status)
	w.mu.Unlock()
}

func (w *fakeWindow) counts() (hidden, shown int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.hidden, w.shown
}

func (w *fakeWindow) lastStatus() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.statuses) == 0 {
		return ""
	}
	return w.statuses[len(w.statuses)-1]
}

// TestTrayCloseHidesWindowWithoutQuitting —— 判据 1（本轮新增的关键判据）：
// 无活会话时关窗 = 隐藏，进程不退；随后托盘能把窗口叫回来。
func TestTrayCloseHidesWindowWithoutQuitting(t *testing.T) {
	t.Parallel()
	fake := newCloseFakeApplication(false)
	window := newFakeWindow(true)
	quit := make(chan struct{}, 1)
	coordinator := newCloseCoordinator(fake, func() { quit <- struct{}{} })
	coordinator.attachWindow(window)

	if !coordinator.BeforeClose() {
		t.Fatal("托盘在的时候关窗必须被拦下（Wails 不许退出应用）")
	}
	if hidden, _ := window.counts(); hidden != 1 {
		t.Fatalf("关窗必须把窗口藏起来，实际 hide=%d", hidden)
	}
	select {
	case <-quit:
		t.Fatal("无活会话关窗就退出了：关窗 ≠ 退服（D23）")
	default:
	}
	fake.mu.Lock()
	beginCalls := fake.beginCalls
	fake.mu.Unlock()
	if beginCalls != 0 {
		t.Fatalf("仅仅隐藏窗口就拒了新活（BeginGracefulShutdown=%d 次）：唤回窗口后输入会被永久拒掉", beginCalls)
	}
	if got := window.lastStatus(); got != trayStatusHidden {
		t.Fatalf("托盘状态 = %q，want %q（人要知道窗口是被藏了，不是退了）", got, trayStatusHidden)
	}

	// 托盘点击"显示窗口" → 窗口回来，且没有触发任何退出流程。
	newTrayMenu(window, coordinator).Show()
	if _, shown := window.counts(); shown != 1 {
		t.Fatalf("托盘唤回没有调用 Show（shown=%d）", shown)
	}
	if !coordinator.BeforeClose() {
		t.Fatal("再次关窗仍必须被拦下（仍然只是隐藏）")
	}
	select {
	case <-quit:
		t.Fatal("唤回后再关窗也不许退出")
	default:
	}
}

// TestTrayCloseDrainsRunningChatThenQuits —— 判据 2：
// 有活会话时保留既有语义（等 idle → 退出；超时才取消），并只发一次拒新活。
func TestTrayCloseDrainsRunningChatThenQuits(t *testing.T) {
	t.Parallel()
	fake := newCloseFakeApplication(true)
	window := newFakeWindow(true)
	quit := make(chan struct{}, 1)
	coordinator := newCloseCoordinator(fake, func() { quit <- struct{}{} })
	coordinator.attachWindow(window)

	if !coordinator.BeforeClose() {
		t.Fatal("有活会话时关窗必须被拦下")
	}
	if hidden, _ := window.counts(); hidden != 1 {
		t.Fatal("有活会话时窗口也要先藏起来（等会话收尾期间不许卡住窗口）")
	}
	select {
	case <-fake.waitStarted:
	case <-time.After(time.Second):
		t.Fatal("关窗没有进入等 idle")
	}
	if got := window.lastStatus(); got != trayStatusDraining {
		t.Fatalf("托盘状态 = %q，want %q", got, trayStatusDraining)
	}
	select {
	case <-quit:
		t.Fatal("会话还在跑就退出了（硬杀）")
	default:
	}

	close(fake.idle)
	select {
	case <-quit:
	case <-time.After(time.Second):
		t.Fatal("会话收尾后没有退出")
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.beginCalls != 1 || fake.waitCalls != 1 {
		t.Fatalf("收尾调用 begin=%d wait=%d，want 1/1", fake.beginCalls, fake.waitCalls)
	}
}

// TestTrayQuitIsTheOnlyHardExit —— 判据 3：
// 托盘"退出"即使无活会话也走同一段收尾（拒新活 + 收尾 + quit），不是裸 runtime.Quit。
func TestTrayQuitIsTheOnlyHardExit(t *testing.T) {
	t.Parallel()
	fake := newCloseFakeApplication(false)
	window := newFakeWindow(true)
	quit := make(chan struct{}, 1)
	coordinator := newCloseCoordinator(fake, func() { quit <- struct{}{} })
	coordinator.attachWindow(window)
	menu := newTrayMenu(window, coordinator)

	menu.Quit()
	select {
	case <-quit:
	case <-time.After(time.Second):
		t.Fatal("托盘退出没有真的退出（无活会话时应立刻 quit）")
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.beginCalls != 1 {
		t.Fatalf("托盘退出必须拒新活一次（begin=%d）", fake.beginCalls)
	}
	if got := window.lastStatus(); got != trayStatusQuitting {
		t.Fatalf("托盘状态 = %q，want %q", got, trayStatusQuitting)
	}
	// 退出之后 Wails 的 OnBeforeClose 要能被放行（否则程序被判"关不掉"）。
	if coordinator.BeforeClose() {
		t.Fatal("退出完成后关窗必须被放行")
	}
}

// TestTrayQuitWhileChatRunningStillWaits —— 托盘退出也不许硬杀。
func TestTrayQuitWhileChatRunningStillWaits(t *testing.T) {
	t.Parallel()
	fake := newCloseFakeApplication(true)
	window := newFakeWindow(true)
	quit := make(chan struct{}, 1)
	coordinator := newCloseCoordinator(fake, func() { quit <- struct{}{} })
	coordinator.attachWindow(window)

	coordinator.QuitFromTray()
	select {
	case <-fake.waitStarted:
	case <-time.After(time.Second):
		t.Fatal("托盘退出没有进入等 idle")
	}
	select {
	case <-quit:
		t.Fatal("托盘退出硬杀了运行中的会话")
	default:
	}
	close(fake.idle)
	select {
	case <-quit:
	case <-time.After(time.Second):
		t.Fatal("会话收尾后托盘退出没有完成")
	}
}

// TestCloseWithoutTrayFallsBackToQuit —— 判据 4：
// 托盘没起来时关窗必须回到"关窗即退出"，不能留下一个藏起来叫不出的进程。
func TestCloseWithoutTrayFallsBackToQuit(t *testing.T) {
	t.Parallel()
	fake := newCloseFakeApplication(false)
	window := newFakeWindow(false) // 托盘没起来
	coordinator := newCloseCoordinator(fake, nil)
	coordinator.attachWindow(window)

	if coordinator.BeforeClose() {
		t.Fatal("托盘不可用时关窗必须被放行（否则窗口藏了、托盘又没有，进程叫不出来）")
	}
	if hidden, _ := window.counts(); hidden != 0 {
		t.Fatalf("托盘不可用时不该隐藏窗口（hide=%d）", hidden)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.beginCalls != 1 {
		t.Fatalf("无托盘关窗仍是旧语义：拒新活一次（begin=%d）", fake.beginCalls)
	}
}
