package sessiondapp

import (
	"context"
	"time"

	seetelemetry "github.com/RedHuang-0622/seelex/internal/telemetry"
)

// child_completion_watch.go —— 下级会话终态 → 父会话自动回填的唤醒观察者。
//
// 为什么需要它：`session_spawn` 派出的下级会话由 hub 拉起、活在独立进程里，不再
// 登记进父进程的后台作业表（B10a 删除了旧的 subagent 作业登记）；而自动回填
// （application/execution.CompletionApplication）只在本进程的作业变化信号上醒来。
// 结果下级跑完后，父会话收不到任何终态回填（"被动返回失效"）。
//
// 这条观察者只做三件事：收到下级活动信号或处于活跃下级期间按节奏向 hub 对账一次
// （`ReconcileChildSessions`）→ 触发既有的作业变化信号（`SignalAsyncRunEvents`）→
// 若名下已无未终态下级就停掉节拍，只等下一次活动信号。回填判据与提示词仍在
// CompletionApplication（单一实现），这里不写第二份。

// childCompletionWatchInterval 是名下仍有活跃下级时的对账节奏。
const childCompletionWatchInterval = time.Second

// childCompletionRuntime 是观察者用到的窄面（生产实现 = *assemble.Runtime）。
type childCompletionRuntime interface {
	ReconcileChildSessions(ctx context.Context) error
	ChildSessionActivityEvents() <-chan struct{}
	ChildSessionsActive() bool
	SignalAsyncRunEvents()
}

// startChildCompletionWatch 启动观察者，返回停止函数（幂等、等待 goroutine 退出）。
func startChildCompletionWatch(
	ctx context.Context,
	runtime childCompletionRuntime,
	sessionID string,
	interval time.Duration,
	warn func(string),
) func() {
	if runtime == nil {
		return func() {}
	}
	if interval <= 0 {
		interval = childCompletionWatchInterval
	}
	if ctx == nil {
		ctx = context.Background()
	}
	watchCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		var ticker *time.Ticker
		var ticks <-chan time.Time
		setActive := func(active bool) {
			if active {
				if ticker == nil {
					ticker = time.NewTicker(interval)
					ticks = ticker.C
				}
				return
			}
			if ticker != nil {
				ticker.Stop()
				ticker = nil
				ticks = nil
			}
		}
		lastErr := ""
		reconcile := func() {
			reconcileCtx := seetelemetry.WithSessionID(watchCtx, sessionID)
			if err := runtime.ReconcileChildSessions(reconcileCtx); err != nil {
				message := err.Error()
				if warn != nil && message != lastErr {
					warn("[sessiond] 下级会话完成对账失败：" + message + "\n")
				}
				lastErr = message
				return
			}
			lastErr = ""
			// 终态下级是否值得回填、父会话是否空闲仍由 CompletionApplication 判定。
			runtime.SignalAsyncRunEvents()
		}
		activity := runtime.ChildSessionActivityEvents()
		reconcile()
		setActive(runtime.ChildSessionsActive())
		for {
			select {
			case <-watchCtx.Done():
				setActive(false)
				return
			case <-activity:
				reconcile()
				setActive(runtime.ChildSessionsActive())
			case <-ticks:
				reconcile()
				setActive(runtime.ChildSessionsActive())
			}
		}
	}()
	var once bool
	return func() {
		if once {
			return
		}
		once = true
		cancel()
		<-done
	}
}
