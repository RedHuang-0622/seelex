// Package lifecycle contains application-level drain, cancellation, shutdown and
// fail-fast policies. It depends only on consumer-provided callbacks.
package lifecycle

import (
	"context"
	"errors"
)

// Deps supplies the lifecycle owner's state and cleanup actions.
type Deps struct {
	SetDraining            func()
	Idle                   func() <-chan struct{}
	AnyRunning             func() bool
	ReadCancels            func() []context.CancelFunc
	CancelChat             func(requestID string) bool
	BeginShutdown          func() bool
	FlushToolRecords       func()
	StopCatalogRefresh     func()
	CloseSessions          func()
	StopLifecycleConsumers func()
	CloseWorkTable         func()
	ShutdownApproval       func()
}

// Application owns lifecycle command ordering, not the underlying session state.
type Application struct {
	deps Deps
}

// New constructs a lifecycle application.
func New(deps Deps) *Application {
	return &Application{deps: deps}
}

// BeginGracefulShutdown stops accepting new input while allowing accepted work to finish.
func (application *Application) BeginGracefulShutdown() {
	application.deps.SetDraining()
}

// WaitForIdle waits until the host reports idle or the context is canceled.
func (application *Application) WaitForIdle(ctx context.Context) error {
	for {
		idle := application.deps.Idle()
		select {
		case <-idle:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// AnyChatRunning reports whether any session still owns a running turn.
func (application *Application) AnyChatRunning() bool {
	return application.deps.AnyRunning()
}

// CancelAllChats cancels every running session.
func (application *Application) CancelAllChats() {
	for _, cancel := range application.deps.ReadCancels() {
		cancel()
	}
}

// ErrNoRunningTurn 报告"这次 cancel 没有可停的回合"：requestID 已结束、会话本来空闲，
// 或者取消窗口已经过去。null 形态下回调只回一个 bool（`false` = 没有可停的回合），
// D21 把它提升成一条**可区分**的失败：前端因此能说"没有正在运行的回合"，而不是
// 静默当成功。
var ErrNoRunningTurn = errors.New("lifecycle: no running turn to cancel")

// CancelChat cancels the current turn, treating requestID as advisory.
//
// 它是"停回合"这条真动作的入口（过界 = `turn.off`）：owner 侧失败有两种——回调没装配，
// 以及没有可停的回合。两者都原样上报（D21），不压成 `false`。
func (application *Application) CancelChat(requestID string) (bool, error) {
	if application == nil || application.deps.CancelChat == nil {
		return false, errors.New("lifecycle: cancel callback is not wired")
	}
	if !application.deps.CancelChat(requestID) {
		return false, ErrNoRunningTurn
	}
	return true, nil
}

// Shutdown performs the fixed, idempotent cleanup sequence.
func (application *Application) Shutdown() {
	if !application.deps.BeginShutdown() {
		return
	}
	application.deps.FlushToolRecords()
	application.deps.StopCatalogRefresh()
	application.deps.CloseSessions()
	application.deps.StopLifecycleConsumers()
	application.deps.CloseWorkTable()
	application.deps.ShutdownApproval()
}
