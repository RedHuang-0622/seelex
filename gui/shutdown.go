package gui

import (
	"context"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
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

	// cascadeTimeout 是级联收尾的墙钟上限（与板侧 board.shutdown 的缺省 8s 同源）。
	// 它是**上限**而不是等待时长：回执不等收尾，这里只约束"发命令 + 拿到受理"。
	cascadeTimeout = 8 * time.Second

	// trayStatusSessionHosted 是"会话在后台宿主里跑着，本窗口可以关"的那一行（P2）。
	//
	// 它必须与"本进程还在跑"分开表述：拆分之后关掉窗口**不等于**会话停了——人看
	// 到"后台运行中"时最容易误以为"程序还活着所以我不能关电脑"，而事实相反。
	trayStatusSessionHosted = "会话在后台宿主里运行（本窗口可随时关闭，托盘退出才收尾）"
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
func countRunningSessions(sessions []protocol.SessionInfo) int {
	running := 0
	for _, session := range sessions {
		if session.Status == protocol.SessionStatusRunning {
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
	// TrayActive 报告托盘图标**是否真的在**。
	//
	// ⚠ P2 起它**不再参与关窗判定**（关窗恒隐藏）：托盘起不来也不能"把程序藏死"，
	// 所以兜底改成了两件别的东西——二次启动唤回（单实例锁）+ 窗口内"退出 Seelex"
	// 走同一个 QuitFromTray。这里的读数只用于状态文案与自检。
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

	// residency 是**驱动面的收工口**（v7 `board.shutdown`）。nil = 没有板子
	// （mono 形态 / 板子没起来）：此时退出只断连接，不级联。
	//
	// 级联只在 QuitFromTray 里发生一次（收尾只允许一处实现）；关窗永远不看它。
	residency port.Residency

	mu      sync.Mutex
	waiting bool
	ready   bool
	// cascaded 记录级联是否已经发出（托盘"退出"被连点时只发一次）。
	cascaded bool
	// begun 记录 BeginGracefulShutdown 是否已经发出：托盘"退出"可能被点好几次，
	// 拒新活只该发一次（重复发等于让"退出中途还能不能继续打字"取决于点了几个）。
	begun   bool
	status  string
	timeout time.Duration
	// diag 是级联诊断的落点（装配时给；nil = os.Stderr）。
	//
	// 为什么是**每个 coordinator 的字段**而不是包级全局：读它的不是当前协程。
	// QuitFromTray 会在后台协程里跑完整个级联（bridge.QuitSeelex 就是 go 拉的），
	// 那个协程的寿命与"谁把全局换成了缓冲"毫无关系——谁先谁后由调度决定，
	// 于是 -race 下就是一条真竞态（m8：夹具 t.Cleanup 还原全局，后台协程还在读）。
	// 落点跟着 coordinator 走，就不存在"两个用例共用一个可写全局"这件事。
	diag io.Writer
}

func newCloseCoordinator(turn TurnControl, quit func()) *closeCoordinator {
	return newCloseCoordinatorWithTimeout(turn, quit, defaultGracefulCloseTimeout)
}

func newCloseCoordinatorWithTimeout(turn TurnControl, quit func(), timeout time.Duration) *closeCoordinator {
	if timeout <= 0 {
		timeout = defaultGracefulCloseTimeout
	}
	// diag 缺省 os.Stderr：生产形态与"直接 fmt.Fprintf(os.Stderr, ...)"逐字节等价。
	return &closeCoordinator{turn: turn, quit: quit, timeout: timeout, diag: os.Stderr}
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
// **P2 定死：关窗恒隐藏（返回 true），永远不触发收尾。**
//
// 三条分支（判据 R1/R3/R6）：
//   - 已经在真退出（ready）：放行，让 Wails 收尾（这是唯一会返回 false 的情形，
//     而它只可能出现在 QuitFromTray 已经把级联走完之后）；
//   - 正在退出（waiting）：继续阻止（托盘的"退出"已经在等会话收尾）；
//   - 其余一切情况：`window.Hide()` 并继续阻止。
//
// 为什么**不再看** `TrayActive()`：托盘在不在，都不改变"关窗 ≠ 退出"这条契约。
// 托盘起不来时"藏死"的风险由两件事兜底——二次启动唤回（单实例锁把窗口叫回来）
// 与窗口内"退出 Seelex"按钮（走同一个 QuitFromTray）。用"托盘不在就关窗即退出"
// 来兜底是拿"关窗会丢会话"换"关窗不会藏死"，在拆分之后这个交换彻底不成立：
// 会话在 sessiond 里，本窗口藏起来什么都不影响，退出的表达权归托盘与那个按钮。
//
// 没有窗口宿主（nil）时什么都不做并返回 true：这是**单元测试与旧形态**的路径，
// 宁可不关窗，也不在无人值守的情况下走收尾。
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

	if window == nil {
		return true
	}
	// 关窗 = 藏起来。**不**调 BeginGracefulShutdown（窗口还能再唤出来，把输入面
	// 永久拒掉等于"藏起来的那扇窗变成了只读"），**不**起 finishWhenIdle
	// （那会让进程在这一轮跑完后自己消失——收尾是显式动作）。
	window.Hide()
	coordinator.setStatus(coordinator.hiddenStatus())
	return true
}

// Quitting 报告本进程是否正在真退出（级联已开始）。
//
// 二次启动的唤回要用它：正在退出时把窗口叫回来，只会让人对着一扇马上消失的窗。
func (coordinator *closeCoordinator) Quitting() bool {
	coordinator.mu.Lock()
	defer coordinator.mu.Unlock()
	return coordinator.waiting || coordinator.ready
}

// attachResidency 接上驱动面的收工口（nil = 没有板子：退出只断连接）。
//
// 它在 wails.Run 之前接上：托盘回调可能在窗口建好之后随时被点到。
func (coordinator *closeCoordinator) attachResidency(residency port.Residency) {
	coordinator.mu.Lock()
	coordinator.residency = residency
	coordinator.mu.Unlock()
}

// shutdownCascade 是"整台机器收工"的**唯一**调用点（R3）。
//
// 顺序不可换：先请板子把宿主收干净（`board.shutdown`，回执不等收尾），再走本进程
// 自己的收尾（拒新活 → 等 idle → quit）。反过来会让本进程先死，板子那侧的收尾
// 就没人等——而托盘"退出"承诺的是"三样东西都收掉"。
//
// 失败**不阻断**退出：板子可能已经不在了（那时也没有要收的宿主），本进程仍要退；
// 但失败必须留痕（状态行 + stderr），不能让人以为"点了就都收了"。
func (coordinator *closeCoordinator) shutdownCascade() {
	coordinator.mu.Lock()
	residency := coordinator.residency
	cascaded := coordinator.cascaded
	// 落点在同一把锁里取出：整个级联只读这一次，读到的值归本次调用所有。
	diag := coordinator.diagnosticsLocked()
	// 只发一次：托盘"退出"可能被点好几次（人急了会连点），而"整台机器收工"发两遍
	// 会让同一批宿主收到两套指令。板侧也幂等，但驱动侧不该指望别人兜底。
	coordinator.cascaded = true
	coordinator.mu.Unlock()
	if residency == nil || cascaded {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), cascadeTimeout)
	defer cancel()
	receipt, err := residency.Shutdown(ctx, port.ShutdownRequest{
		Mode: port.ShutdownDrain, Timeout: cascadeTimeout, Wait: true,
	})
	if err != nil {
		// 板子收不到命令：宿主会随着它的进程退出被租约 TTL 兜底收走（D10），
		// 但这次"退出"就不是干净的一次——如实写出来。
		fmt.Fprintf(diag, "seelex: 级联收尾没发出去（%v）；宿主将由租约 TTL 兜底\n", err)
		return
	}
	if !receipt.Accepted || len(receipt.Hosts) > 0 {
		fmt.Fprintf(diag, "seelex: 级联收尾已受理（mode=%s，在册宿主 %d 个）\n",
			receipt.Mode, len(receipt.Hosts))
	}
}

// hiddenStatus 是"窗口藏起来了"的那一行：有活会话必须把"还在干活"写出来，
// 否则用户会以为进程只是常驻挂着、没在跑东西。
func (coordinator *closeCoordinator) hiddenStatus() string {
	if !coordinator.hasActiveChat() {
		return trayStatusHidden
	}
	return trayStatusRunning(coordinator.runningChats())
}

// setDiagnostics 换掉本 coordinator 的级联诊断落点（测试断言留痕用；nil = os.Stderr）。
//
// 它换的是**这一个** coordinator，不碰进程级 stderr：并行用例各有各的落点，
// 也就不再有"还原全局时后台协程还在读"的那个窗口。
func (coordinator *closeCoordinator) setDiagnostics(writer io.Writer) {
	coordinator.mu.Lock()
	coordinator.diag = writer
	coordinator.mu.Unlock()
}

// diagnostics 读本 coordinator 的级联诊断落点（缺省 os.Stderr）。
func (coordinator *closeCoordinator) diagnostics() io.Writer {
	coordinator.mu.Lock()
	defer coordinator.mu.Unlock()
	return coordinator.diagnosticsLocked()
}

// diagnosticsLocked 同 diagnostics，但要求调用方已持有 coordinator.mu
// （shutdownCascade 在临界区里顺手取出，避免"取落点"与"换落点"交错）。
func (coordinator *closeCoordinator) diagnosticsLocked() io.Writer {
	if coordinator.diag == nil {
		return os.Stderr
	}
	return coordinator.diag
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
	// 第一步永远是级联：请板子把在册宿主收干净（board.shutdown）。
	// 幂等性由板侧保证（收尾中再收到一次只回执），所以点两次"退出"不会收两遍。
	coordinator.shutdownCascade()
	if coordinator.drain(trayStatusQuitting) {
		// finishWhenIdle 会在会话收敛（或超时取消）之后 completeClose。
		return
	}
	coordinator.completeClose()
}

// CloseCurrentFrontend asks the hub to revoke this frontend and kill this
// process only. Other frontends and sessiond hosts remain alive.
func (coordinator *closeCoordinator) CloseCurrentFrontend() {
	coordinator.mu.Lock()
	residency := coordinator.residency
	diag := coordinator.diagnosticsLocked()
	coordinator.mu.Unlock()
	if residency == nil {
		coordinator.QuitFromTray()
		return
	}
	coordinator.setStatus("正在关闭当前前端…")
	ctx, cancel := context.WithTimeout(context.Background(), cascadeTimeout)
	receipt, err := residency.CloseFrontend(ctx)
	cancel()
	if err != nil || !receipt.Accepted {
		if err != nil {
			fmt.Fprintf(diag, "seelex: hub 关闭当前前端失败（%v），仅本地退出，不触发全局收尾\n", err)
		}
		// frontend.close is the only operation allowed to terminate one
		// frontend. If its receipt fails, falling back to global shutdown would
		// cross the ownership boundary and kill sessiond/hub. Close only this
		// process; the hub's idle lifecycle will collect an unused hub.
		coordinator.completeClose()
		return
	}
	// Hub kills after writing the receipt. Keep a local fallback so a failed OS
	// kill cannot leave an unclosable frontend.
	time.AfterFunc(2*time.Second, coordinator.completeClose)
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
		// 收尾路径没有请求作用域（关窗/托盘退出不是一次前端 invoke），这里交
		// context.Background()：`BeginGracefulShutdown` 只置本进程 draining 位，
		// 不等待、不跨边界。
		coordinator.turn.BeginGracefulShutdown(context.Background())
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
	// 同上：收尾路径没有请求作用域，交 context.Background()（纯内存读，不等待）。
	return coordinator.turn.AnyChatRunning(context.Background())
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
	coordinator.turn.CancelAllChats(context.Background())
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
