package sessiondapp

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// sessiond_idle.go 是会话宿主的**休眠生命周期**（决策 D27：空闲 → 休眠，永不主动退出）。
//
// 口径（用户决定 2.4 / WORK-PLAN D27）：
//
//   - **空闲** = 没有在跑回合（复用 `currentPhase() == idle`：`running` 与宿主声明的
//     `busy_reasons` 都空）；
//   - 空闲**超过阈值**（`--idle-suspend`，缺省 30m，`0`/`off` 关闭）→ **释放会话驻留**
//     （本进程里这个会话的执行面 + 桥侧会话本体），但**进程、与板的连接、租约、
//     `host.register` 的在册行一律不动**；
//   - **唤醒** = 下一次 `host.deliver` 走既有恢复路径（`RunTurn` → `ActivateSession` →
//     `InitEngine` 按磁盘事实重建会话），不需要唤醒指令、也不需要新协议方法（C3/D22）。
//
// 为什么只休眠、不自退：自退会让 hub 的租约/在册表拿着一条死连接（板上那行还在，
// 进程却没了），"谁能关机"也会分裂成两处。**关机只有一个来源：他人**——hub 的
// `host.drain` / `host.kill` / `board.shutdown`，或父进程（subsession 的 parent-watch）。
// 本文件**不产生任何停止信号**：没有 `os.Exit`、不返回 `ErrHostStopped`、
// 不关连接、不 deregister、不碰租约（静态判据见 `sessiond_idle_test.go`
// 的 `TestSessiondHasNoSelfExitPath`）。
//
// 三件"不在这里判"的事（边界唯一性，§5.2-2）：
//
//   - **忙不忙**：复用 `SessiondHost.currentPhase()`，不另造一套读数；
//   - **在飞 fork / 在途后台命令 / 桥的活跃别名**：由**既有**释放守卫
//     `kernel/sessionpolicy/bundle_release.go` 判，它说不行就保持驻留并如实报一句，
//     本文件不复制那份判据；
//   - **未被 pin**：`user_pinned` / `awaiting_approval` 是**板侧**事实
//     （`contract/hub/board.go` 的 `PinReason`），宿主进程看不见；而且**不需要**——
//     休眠不摘在册、不退租约、不断连接，pin 挡的是"被淘汰 / 被杀"，
//     与"释放本进程内存"不是同一件事。日后若板子把 pin 状态下发到宿主，
//     应该在 `idleSuspendLoop.step` 这**同一个**判据里加一格读数，不许另开一个循环。
//
// 触发点只有一处：`idleSuspendLoop`（一个判据 `step` + 一个阈值 `threshold`）。
// 仓里不存在第二处"空闲就干点什么"的判断：入口（`infra/sessiond/main.go`）只解析
// 时长并交给 `boot`，自己不做任何生命周期判断。

// DefaultIdleSuspend 是缺省的空闲休眠阈值（30 分钟）。
//
// 它只在**入口的参数缺省值**上出现一次（`infra/sessiond/main.go`）；`boot` 里
// 零值 = 关闭，这样程序化装配（测试、子会话）不会意外带上 30 分钟的定时器。
const DefaultIdleSuspend = 30 * time.Minute

// ParseIdleSuspend 解析 `--idle-suspend` 的取值：时长，或 `0`/`off`(= 关闭)。
//
// 解析放在 boot 而不是入口：阈值只该有一个来源，入口只负责把字符串递进来。
// 负值显式拒绝（"负的等待"没有语义，静默当成 0 会让人以为开着）。
func ParseIdleSuspend(value string) (time.Duration, error) {
	trimmed := strings.TrimSpace(strings.ToLower(value))
	switch trimmed {
	case "", "off", "none", "disabled", "0":
		return 0, nil
	}
	parsed, err := time.ParseDuration(trimmed)
	if err != nil {
		return 0, fmt.Errorf("只接受时长（如 30m / 90s）或 off|0：%w", err)
	}
	if parsed < 0 {
		return 0, fmt.Errorf("阈值不得为负（0|off = 关闭）：%s", parsed)
	}
	return parsed, nil
}

// idleSuspendOutcome 是一次休眠动作的结论（人读与判据都要能看见"到底释放了什么"）。
type idleSuspendOutcome struct {
	// AlreadyDormant 报告本进程此刻没有驻留可释放（从未跑过回合，或已经休眠过）。
	AlreadyDormant bool
	// EngineUnloaded 报告执行面（端口侧的会话引擎实例）已卸载。
	EngineUnloaded bool
	// Stranded 非空 = 桥侧会话本体**按既有守卫保持驻留**，内容是理由（不是错误）。
	Stranded string
}

// suspendSessionResidency 是休眠动作的**唯一实现**：释放本进程里那个会话的驻留。
//
// 两格动作都是既有的，本函数只决定顺序（与 `application/session/release.go` 的
// `ReleaseIdle` 同序：先卸执行面，再放桥侧本体）：
//
//  1. `EnginePort.UnloadSession` —— 丢本端口的会话引擎实例（引擎还有调用在飞就报忙，
//     本轮不睡，下一轮再判）；
//  2. `assemble.Runtime.ReleaseSessionBundle` —— 桥侧会话本体（框架 Session + 会话
//     上下文存储，即"打开过一次这个会话"留下的最重那份内存）。它的判据在
//     `kernel/sessionpolicy/bundle_release.go`：在飞 fork / 在途后台命令 / 仍是桥的
//     活跃别名 ⇒ 拒绝。**拒绝不是错误**：保持驻留，如实报一句，不半途释放。
//
// 两者都不碰租约、连接、在册表与 phase：板上看到的仍是同一个 pid、同一个 epoch、
// 同一个 idle。
func (a *SessiondApp) suspendSessionResidency() (idleSuspendOutcome, error) {
	var outcome idleSuspendOutcome
	if a == nil || a.assembly == nil || a.assembly.Engine == nil {
		outcome.AlreadyDormant = true
		outcome.Stranded = "本进程没有装配执行面（EnginePort 缺席）：没有可释放的驻留"
		return outcome, nil
	}
	sessionID := a.opts.SessionID
	// "端口里没有这个会话的引擎实例" = 从未跑过回合，或上一次休眠已经卸掉：
	// 无事可做（幂等），这不是失败。
	if !a.assembly.Engine.HasSession(sessionID) {
		outcome.AlreadyDormant = true
		return outcome, nil
	}
	if err := a.assembly.Engine.UnloadSession(sessionID); err != nil {
		return outcome, err
	}
	outcome.EngineUnloaded = true
	if a.assembly.Runtime == nil {
		outcome.Stranded = "本进程没有装配 Runtime：桥侧会话本体无处释放"
		return outcome, nil
	}
	if a.assembly.Runtime.ReleaseSessionBundle(sessionID) {
		return outcome, nil
	}
	outcome.Stranded = "桥侧会话本体按既有守卫保持驻留" +
		"（kernel/sessionpolicy/bundle_release.go：在飞 fork / 在途后台命令 / 仍是桥的活跃别名）；" +
		"释放判据不在本进程复制"
	return outcome, nil
}

// idleSuspendLoop 是空闲休眠的**唯一触发点**：一个判据（step）+ 一个阈值（threshold）。
//
// 状态只有两格：
//
//   - `idleSince`：**第一次观测到空闲**的时刻（不是"开始忙"的时刻——没有任何活动
//     钩子会告诉我们那一刻，本进程不去改宿主的时间线，所以阈值最多晚一个检查周期）；
//   - `slept`：这一轮空闲是否已经睡过。它保证"一次空闲窗口只休眠一次"，
//     一旦有活动（`phase != idle`）就复位，下一次空闲重新计时。
type idleSuspendLoop struct {
	threshold time.Duration
	now       func() time.Time
	phase     func() string
	suspend   func() (idleSuspendOutcome, error)
	sessionID string
	out       io.Writer
	errOut    io.Writer

	idleSince time.Time
	slept     bool
}

// step 做一次判据，最多做一次动作。**不返回错误**：休眠失败不许变成"宿主退场"，
// 只报一句、下一轮再判。
func (l *idleSuspendLoop) step(now time.Time) {
	if l == nil || l.threshold <= 0 || l.phase == nil || l.suspend == nil {
		return
	}
	if l.phase() != contracthub.HostPhaseIdle {
		// 有活动：计时归零、允许下一次空闲再睡（唤醒就是这里复位出来的）。
		l.idleSince = time.Time{}
		l.slept = false
		return
	}
	if l.idleSince.IsZero() {
		l.idleSince = now
		return
	}
	if l.slept || now.Sub(l.idleSince) < l.threshold {
		return
	}
	outcome, err := l.suspend()
	if err != nil {
		// 不是退场，是这一轮没睡成（例如引擎还有调用在飞）：说明原因，下一轮再判。
		_, _ = fmt.Fprintf(l.errOut,
			"[sessiond] 空闲休眠未成：%v（进程/连接/租约都不动，下一轮再判）\n", err)
		return
	}
	l.slept = true
	if outcome.AlreadyDormant {
		_, _ = fmt.Fprintf(l.out,
			"空闲休眠：本进程此刻没有驻留可释放（session=%s；进程/连接/租约/在册表一律不动）\n",
			l.sessionID)
	} else {
		_, _ = fmt.Fprintf(l.out,
			"空闲休眠：已释放会话驻留（session=%s 执行面=已卸载；进程/连接/租约/在册表保持，"+
				"下一次 host.deliver 自动唤醒并冷加载）\n", l.sessionID)
	}
	if outcome.Stranded != "" {
		_, _ = fmt.Fprintf(l.errOut, "[sessiond] 空闲休眠：%s\n", outcome.Stranded)
	}
}

// run 只决定"多久看一次"；判据与阈值全在 step 里（休眠的触发点仍然只有一处）。
func (l *idleSuspendLoop) run(tick time.Duration, stop <-chan struct{}) {
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			l.step(l.now())
		}
	}
}

// idleSuspendTick 是**检查周期**，不是第二个阈值：它只决定"多久看一次"，
// 阈值仍只有 `opts.IdleSuspend` 一个（1s ≤ tick ≤ 1m）。
func idleSuspendTick(threshold time.Duration) time.Duration {
	tick := threshold / 8
	if tick < time.Second {
		tick = time.Second
	}
	if tick > time.Minute {
		tick = time.Minute
	}
	return tick
}

// startIdleSuspend 起本进程唯一的空闲休眠触发点，返回幂等的 stop。
//
// 阈值 ≤ 0（`--idle-suspend=0|off`）= 关闭：不起 goroutine、不打印（人显式关的）。
func (a *SessiondApp) startIdleSuspend(host *SessiondHost) func() {
	if a == nil || host == nil || a.opts.IdleSuspend <= 0 {
		return func() {}
	}
	_, _ = fmt.Fprintf(a.opts.Out,
		"空闲休眠：阈值=%s（休眠 ≠ 退出：进程/连接/租约/在册表保持；本进程不会因空闲退出）\n",
		a.opts.IdleSuspend)
	loop := &idleSuspendLoop{
		threshold: a.opts.IdleSuspend,
		now:       time.Now,
		phase:     host.currentPhase,
		suspend:   a.suspendSessionResidency,
		sessionID: a.opts.SessionID,
		out:       a.opts.Out,
		errOut:    a.opts.ErrOut,
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		loop.run(idleSuspendTick(a.opts.IdleSuspend), stop)
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(stop)
			<-done
		})
	}
}
