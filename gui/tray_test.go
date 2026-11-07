package gui

// tray_test.go 是 wi-p4-gui-tray 关窗语义的判据（不需要窗口，也不需要托盘）：
//
//  1. 托盘在 + 无活会话：关窗 → **隐藏**，进程不退、输入不被永久拒绝；
//  2. 托盘在 + 有活会话：关窗 → **也只隐藏**，且**不**启动收尾（不调
//     BeginGracefulShutdown、不起 finishWhenIdle）；托盘状态行写出"N 个回合在跑"；
//  3. 托盘"退出"：唯一的真退出口，收尾（等 idle → 超时才取消 → quit）只在这里发生；
//  4. 托盘没起来（P2 起）：关窗**仍然只隐藏**——"藏死"由二次启动唤回 +\n//     窗口内"退出 Seelex"按钮兜底（后者走同一个 trayMenu.Quit）；
//  5. 菜单动作：显示窗口、关闭当前前端（hub 吊销并杀本进程）、全局退出
//     （sessiond → 所有 frontend → hub）。

import (
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/application"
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

// TestTrayCloseHidesWindowWithoutQuitting —— 判据 1：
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

// TestTrayCloseWithRunningChatDoesNotBeginGracefulShutdown —— 判据 2（本轮修正）：
// 有活会话时关窗**也只隐藏**：不拒新活、不启动 finishWhenIdle、进程不退；
// 托盘状态行显示"N 个回合在跑"。收尾只能由托盘"退出"触发。
func TestTrayCloseWithRunningChatDoesNotBeginGracefulShutdown(t *testing.T) {
	t.Parallel()
	fake := newCloseFakeApplication(true)
	window := newFakeWindow(true)
	quit := make(chan struct{}, 1)
	coordinator := newCloseCoordinator(fake, func() { quit <- struct{}{} })
	coordinator.attachWindow(window)
	coordinator.setRunningCounter(func() int { return 2 })

	if !coordinator.BeforeClose() {
		t.Fatal("有活会话时关窗必须被拦下（关窗只是藏起来，Wails 不许退出应用）")
	}
	if hidden, _ := window.counts(); hidden != 1 {
		t.Fatalf("有活会话时关窗同样只隐藏，实际 hide=%d", hidden)
	}
	select {
	case <-quit:
		t.Fatal("有活会话关窗就退出了：关窗 ≠ 退服（D23）")
	default:
	}
	// 关键判据：关窗不许进入收尾（拒新活 / 等 idle / 跑完自己退出）。
	fake.mu.Lock()
	beginCalls, waitCalls := fake.beginCalls, fake.waitCalls
	fake.mu.Unlock()
	if beginCalls != 0 {
		t.Fatalf("有活会话关窗调了 BeginGracefulShutdown（%d 次）：窗口藏起来了，用户看不见「正在收尾」", beginCalls)
	}
	if waitCalls != 0 {
		t.Fatalf("有活会话关窗启动了 WaitForIdle（%d 次）：进程会在这一轮跑完后自己消失", waitCalls)
	}
	select {
	case <-fake.waitStarted:
		t.Fatal("有活会话关窗启动了 finishWhenIdle（托盘就没有意义了）")
	default:
	}
	if got, want := window.lastStatus(), trayStatusRunning(2); got != want {
		t.Fatalf("托盘状态 = %q，want %q（藏起来以后要让人看见还在干活）", got, want)
	}
	fake.mu.Lock()
	hiddenNow, _ := window.counts()
	t.Logf("关窗后：hidden=%d beginCalls=%d waitCalls=%d finishWhenIdle=未启动 status=%q",
		hiddenNow, fake.beginCalls, fake.waitCalls, window.lastStatus())
	fake.mu.Unlock()

	// 再关一次窗仍只隐藏，不会因为"关过两次"而开始收尾。
	if !coordinator.BeforeClose() {
		t.Fatal("重复关窗仍必须被拦下")
	}
	fake.mu.Lock()
	beginCalls, waitCalls = fake.beginCalls, fake.waitCalls
	fake.mu.Unlock()
	if beginCalls != 0 || waitCalls != 0 {
		t.Fatalf("重复关窗开始收尾了（begin=%d wait=%d）", beginCalls, waitCalls)
	}

	// 收尾只在托盘"退出"这条路上：等 idle（不硬杀）→ 收敛后 quit，拒新活只发一次。
	menu := newTrayMenu(window, coordinator)
	menu.Quit()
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
	if got := window.lastStatus(); got != trayStatusQuitting {
		t.Fatalf("托盘状态 = %q，want %q", got, trayStatusQuitting)
	}
	close(fake.idle)
	select {
	case <-quit:
	case <-time.After(time.Second):
		t.Fatal("会话收尾后托盘退出没有完成")
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.beginCalls != 1 || fake.waitCalls != 1 {
		t.Fatalf("收尾调用 begin=%d wait=%d，want 1/1", fake.beginCalls, fake.waitCalls)
	}
}

// TestTrayQuitIsTheOnlyHardExit —— 判据 3：
// 托盘"退出"即使无活会话也走同一段收尾（拒新活 + quit），不是裸 runtime.Quit。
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

// TestCloseWithoutTrayStillHidesNeverQuits —— 判据 4（P2 口径改写）：
// **托盘没起来时关窗也只隐藏**，不再"关窗即退出"。
//
// 旧口径（关窗即退出）是拿"关窗会丢会话"换"关窗不会藏死"；拆分之后这个交换不成立
// （会话在 sessiond 里，藏窗口什么都不影响）。"藏死"的风险改由两件事兜底，两条都
// 有判据：二次启动唤回（单实例锁，run_wails.go）+ 窗口内"退出 Seelex"按钮
// （Bridge.QuitSeelex → 同一个 trayMenu.Quit，见 TestBridgeQuitSeelexUsesTrayEntry）。
func TestCloseWithoutTrayStillHidesNeverQuits(t *testing.T) {
	t.Parallel()
	fake := newCloseFakeApplication(false)
	window := newFakeWindow(false) // 托盘没起来
	quit := make(chan struct{}, 1)
	coordinator := newCloseCoordinator(fake, func() { quit <- struct{}{} })
	coordinator.attachWindow(window)

	if !coordinator.BeforeClose() {
		t.Fatal("托盘不可用时关窗也必须被拦下（只隐藏）：关窗 ≠ 退出，不看托盘在不在")
	}
	if hidden, _ := window.counts(); hidden != 1 {
		t.Fatalf("关窗必须把窗口藏起来（hide=%d）", hidden)
	}
	select {
	case <-quit:
		t.Fatal("关窗把进程退了：拆分之后关窗只影响前端，不许碰任何收尾")
	default:
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.beginCalls != 0 || fake.waitCalls != 0 {
		t.Fatalf("关窗不许启动收尾（begin=%d wait=%d）", fake.beginCalls, fake.waitCalls)
	}
}

// TestCloseHidesEvenWithoutWindowPort —— 没有窗口宿主（单元测试/旧形态）时
// 关窗同样"不休"：宁可不关窗，也不在无人值守的情况下走收尾。
func TestCloseHidesEvenWithoutWindowPort(t *testing.T) {
	t.Parallel()
	fake := newCloseFakeApplication(true)
	coordinator := newCloseCoordinator(fake, nil)
	if !coordinator.BeforeClose() {
		t.Fatal("没有 windowPort 时关窗也必须被拦下")
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.beginCalls != 0 {
		t.Fatalf("关窗不许拒新活（begin=%d）", fake.beginCalls)
	}
}

// TestTrayStatusRunningCountsRunningSessions —— 状态行里的 N 来自会话目录的
// running 行数（TurnControl 只给布尔 AnyChatRunning，给不出"几个"）。
func TestTrayStatusRunningCountsRunningSessions(t *testing.T) {
	t.Parallel()
	sessions := []application.SessionInfo{
		{ID: "a", Status: application.SessionStatusRunning},
		{ID: "b", Status: application.SessionStatusIdle},
		{ID: "c", Status: application.SessionStatusRunning},
	}
	if got := countRunningSessions(sessions); got != 2 {
		t.Fatalf("countRunningSessions = %d，want 2", got)
	}
	if got := trayStatusRunning(2); got != "2 个回合在跑（点击显示窗口看进度）" {
		t.Fatalf("trayStatusRunning(2) = %q", got)
	}
	// 读面缺位（N=0）也必须有话说：只剩"有回合在跑"，不许显示"0 个回合在跑"。
	if got := trayStatusRunning(0); got == "" || got == trayStatusRunning(2) {
		t.Fatalf("trayStatusRunning(0) = %q，want 不带数字的兜底文案", got)
	}
}

func TestHubOwnedTrayModeIsExplicit(t *testing.T) {
	t.Setenv(hubOwnsTrayEnv, "1")
	if !hubOwnsTray() {
		t.Fatal("hub-owned tray mode should disable the GUI systray")
	}
	t.Setenv(hubOwnsTrayEnv, "")
	if hubOwnsTray() {
		t.Fatal("ordinary GUI launch keeps its standalone tray")
	}
}
