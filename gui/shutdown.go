package gui

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/application"
)

const (
	defaultGracefulCloseTimeout = 5 * time.Second
	// cancelDrainTimeout 是取消全部运行中会话后等待其收尾的预算：取消后每个
	// runChat 立即返回并走持久化收尾（逐会话 flush），正常远快于该上限；到点
	// 仍未收敛则按最佳努力退出（运行中会话由后续 app.Shutdown 兜底）。
	cancelDrainTimeout = 2 * time.Second

	// 托盘上的状态文案（wi-p4-gui-tray）。人只看这一行就能回答
	// "窗口去哪了 / 现在能不能退 / 退了会不会丢活"，所以文案里必须区分
	// "藏起来了但还在干活" 与 "正在退出" 这两态——它们的不可逆性不同。
	trayStatusHidden   = "后台运行中（点击显示窗口）"
	trayStatusQuitting = "正在退出：等会话收尾后关闭进程"
)

// trayStatusRunning 是"窗口藏起来了，但还有回合在跑"的那一行。
//
// 为什么必须带 N：托盘在时关窗**不再**触发收尾（见 BeforeClose），进程会一直活着
// 把这一轮跑完，而窗口已经藏起来了——不把"还在干活"写出来，用户会以为它只是挂着。
// N 来自会话目录的 running 行数（countRunningSessions）：TurnControl 只给布尔
// AnyChatRunning，"几个"要读目录。两者不一致时以"有活"为准，所以 N<=0 也有话说。
func trayStatusRunning(running int) string {
	if running <= 0 {
		return "后台有回合在跑（点击显示窗口看进度）"
	}
	return fmt.Sprintf("%d 个回合在跑（点击显示窗口看进度）", running)
}

// countRunningSessions 数会话目录里处于 running 的行数（托盘状态行的 N）。
func countRunningSessions(sessions []application.SessionInfo) int {
	running := 0
	for _, session := range sessions {
		if session.Status == application.SessionStatusRunning {
			running++
		}
	}
	return running
}

// windowPort 是窗口形态的宿主能力（wi-p4-gui-tray）。
//
// 为什么是端口而不是直接调 runtime：关闭语义（关窗=隐藏 vs 关窗=退出）必须能在
// 没有窗口的测试里被钉死——`go test ./gui` 不带 gui 标签，拿不到 Wails 运行时。
// nil = 没有窗口宿主（旧形态：关窗即退出）。
type windowPort interface {
	// Hide 把窗口藏起来（进程继续跑）。
	Hide()
	// Show 把窗口叫回前台（托盘点击 / 第二次启动 / 托盘菜单）。
	Show()
	// TrayActive 报告托盘图标**是否真的在**。托盘起不来时关窗必须仍能退出：
	// 否则窗口一藏，用户再也叫不出程序。
	TrayActive() bool
	// SetStatus 更新托盘可见状态（tooltip + 菜单里的状态行）。
	SetStatus(string)
}

// closeCoordinator 把"关窗/托盘退出"收敛成一件事：**收尾只发生在真退出路径上**。
//
// wi-p4-gui-tray 的语义（D23）：**关窗 ≠ 退服，也不等于"跑完就退"**。
// 托盘在的时候，关窗（BeforeClose）只把窗口藏起来——不管有没有活会话，都不拒新活、
// 不启动收尾。真正的收尾只有一条路：托盘"退出"（QuitFromTray），它拒新活 →
// 等 idle → 超时才取消全部运行中会话 → quit，全程不硬杀。
type closeCoordinator struct {
	turn   TurnControl
	quit   func()
	window windowPort
	// running 是"现在几个回合在跑"的读面（托盘状态行用；nil = 不报数）。
	running func() int

	mu      sync.Mutex
	waiting bool
	ready   bool
	// begun 记录 BeginGracefulShutdown 是否已经发出：托盘"退出"可能被点好几次，
	// 拒新活只该发一次（重复发等于让"退出中途还能不能继续打字"取决于点了几个）。
	begun   bool
	status  string
	timeout time.Duration
}

func newCloseCoordinator(turn TurnControl, quit func()) *closeCoordinator {
	return newCloseCoordinatorWithTimeout(turn, quit, defaultGracefulCloseTimeout)
}

func newCloseCoordinatorWithTimeout(turn TurnControl, quit func(), timeout time.Duration) *closeCoordinator {
	if timeout <= 0 {
		timeout = defaultGracefulCloseTimeout
	}
	return &closeCoordinator{turn: turn, quit: quit, timeout: timeout}
}

// attachWindow 把窗口宿主接上（必须在 wails.Run 之前完成：OnBeforeClose 只能在
// 建窗之后触发，但托盘回调与状态更新在此之前就可能用到它）。
func (coordinator *closeCoordinator) attachWindow(window windowPort) {
	coordinator.mu.Lock()
	coordinator.window = window
	coordinator.mu.Unlock()
}

// setRunningCounter 接上"几个回合在跑"的读面（托盘状态行的 N）；nil 时不报数。
func (coordinator *closeCoordinator) setRunningCounter(running func() int) {
	coordinator.mu.Lock()
	coordinator.running = running
	coordinator.mu.Unlock()
}

// runningChats 读"几个回合在跑"；没有读面就返回 0（状态行退化成"有回合在跑"）。
func (coordinator *closeCoordinator) runningChats() int {
	coordinator.mu.Lock()
	running := coordinator.running
	coordinator.mu.Unlock()
	if running == nil {
		return 0
	}
	return running()
}

// windowPort 返回当前接上的窗口宿主（nil = 没有）。
func (coordinator *closeCoordinator) windowPort() windowPort {
	coordinator.mu.Lock()
	defer coordinator.mu.Unlock()
	return coordinator.window
}

// Status 返回当前给托盘看的状态文案（空 = 还没进过隐藏/收尾）。
func (coordinator *closeCoordinator) Status() string {
	coordinator.mu.Lock()
	defer coordinator.mu.Unlock()
	return coordinator.status
}

func (coordinator *closeCoordinator) setStatus(status string) {
	coordinator.mu.Lock()
	coordinator.status = status
	window := coordinator.window
	coordinator.mu.Unlock()
	if window != nil && status != "" {
		window.SetStatus(status)
	}
}

// BeforeClose returns true when the native window close must be prevented.
//
// 三条分支（wi-p4-gui-tray 判据）：
//   - 已经在真退出（ready）：放行，让 Wails 收尾；
//   - 正在退出（waiting）：继续阻止（托盘的"退出"已经在等会话收尾）；
//   - 托盘在：**只藏窗口**——有活会话也一样，不调 BeginGracefulShutdown、
//     不起 finishWhenIdle。没有活会话就只是藏起来（进程存活、可从托盘/二次启动唤回）。
//
// 为什么"有活会话关窗"也不收尾：人点 X 的意思是"收起来"，不是"等这一轮跑完就退出"；
// 而且窗口已经藏了，用户看不见"正在收尾"，会以为它还常驻。收尾是显式动作，
// 只发生在托盘"退出"（QuitFromTray）这条路上。
//
// 没有托盘（托盘没起来 / 非 GUI 宿主）时保持旧语义：关窗即退出。
func (coordinator *closeCoordinator) BeforeClose() bool {
	coordinator.mu.Lock()
	if coordinator.ready {
		coordinator.mu.Unlock()
		return false
	}
	if coordinator.waiting {
		coordinator.mu.Unlock()
		return true
	}
	window := coordinator.window
	coordinator.mu.Unlock()

	if window != nil && window.TrayActive() {
		// 关窗 = 藏到托盘。**不**调 BeginGracefulShutdown（窗口还能再唤出来，
		// 把输入面永久拒掉等于"藏起来的那扇窗变成了只读"），**不**起
		// finishWhenIdle（那会让进程在这一轮跑完后自己消失，托盘就没有意义了）。
		window.Hide()
		coordinator.setStatus(coordinator.hiddenStatus())
		return true
	}

	if !coordinator.drain("") {
		return false
	}
	return true
}

// hiddenStatus 是"窗口藏起来了"的那一行：有活会话必须把"还在干活"写出来，
// 否则用户会以为进程只是常驻挂着、没在跑东西。
func (coordinator *closeCoordinator) hiddenStatus() string {
	if !coordinator.hasActiveChat() {
		return trayStatusHidden
	}
	return trayStatusRunning(coordinator.runningChats())
}

// QuitFromTray 是托盘"退出"菜单：唯一的真退出入口。
//
// 与关窗共用同一段收尾（drain：拒新活 → 等 idle → 超时才取消 → quit），
// 差别只有一处：不看窗口是否隐藏、也不问有没有活会话——人已经明确要退出了。
func (coordinator *closeCoordinator) QuitFromTray() {
	coordinator.mu.Lock()
	ready := coordinator.ready
	coordinator.mu.Unlock()
	if ready {
		return
	}
	coordinator.setStatus(trayStatusQuitting)
	if coordinator.drain(trayStatusQuitting) {
		// finishWhenIdle 会在会话收敛（或超时取消）之后 completeClose。
		return
	}
	coordinator.completeClose()
}

// drain 是"开始收尾"的唯一实现：拒新活 → 有活会话就后台等 idle（返回 true，
// 表示已经接管退出流程），当场空闲则返回 false 交给调用方决定（退出还是仅仅隐藏）。
func (coordinator *closeCoordinator) drain(status string) bool {
	coordinator.mu.Lock()
	if coordinator.ready || coordinator.waiting {
		waiting := coordinator.waiting
		coordinator.mu.Unlock()
		return waiting
	}
	begun := coordinator.begun
	coordinator.begun = true
	coordinator.mu.Unlock()

	if !begun {
		coordinator.turn.BeginGracefulShutdown()
	}
	if !coordinator.hasActiveChat() {
		return false
	}

	coordinator.mu.Lock()
	if coordinator.ready {
		// 竞态：等我们判定"有活"的同时另一路已经退出完了。
		coordinator.mu.Unlock()
		return false
	}
	coordinator.waiting = true
	coordinator.mu.Unlock()

	coordinator.setStatus(status)
	go coordinator.finishWhenIdle()
	return true
}

// hasActiveChat 报告是否存在任一会话的运行中回合。AnyChatRunning 读取每个
// 会话单元的权威状态；视图空闲但后台在跑同样算有活。
func (coordinator *closeCoordinator) hasActiveChat() bool {
	return coordinator.turn.AnyChatRunning()
}

func (coordinator *closeCoordinator) finishWhenIdle() {
	ctx, cancel := context.WithTimeout(context.Background(), coordinator.timeout)
	err := coordinator.turn.WaitForIdle(ctx)
	cancel()
	if err != nil {
		// A tool, approval, or provider can fail to settle the chat state. Do
		// not leave the native window indefinitely rejected in that state.
		// 取消全部运行中会话（G0c：后台会话同样占用引擎；只取消视图会话会让
		// WaitForIdle 永远等不到后台收尾）。
		coordinator.cancelActiveChats()
		// 取消后 runChat 走正常收尾（逐会话 flush），再等一个短预算让其收敛，
		// 避免窗口在数据落盘完成前退出。
		drainCtx, drainCancel := context.WithTimeout(context.Background(), cancelDrainTimeout)
		_ = coordinator.turn.WaitForIdle(drainCtx)
		drainCancel()
	}
	coordinator.completeClose()
}

// cancelActiveChats 取消全部运行中会话（视图会话与后台会话）。
func (coordinator *closeCoordinator) cancelActiveChats() {
	coordinator.turn.CancelAllChats()
}

func (coordinator *closeCoordinator) completeClose() {
	coordinator.mu.Lock()
	if coordinator.ready {
		coordinator.mu.Unlock()
		return
	}
	coordinator.ready = true
	coordinator.waiting = false
	coordinator.mu.Unlock()
	if coordinator.quit != nil {
		coordinator.quit()
	}
}
