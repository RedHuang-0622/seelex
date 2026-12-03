// stop.go — 急停（停止键 / host.interrupt）的会话域用例：队列两阶段、暂停位与
// 在飞子会话的暂停。判据**只有这一份**：GUI/TUI 停止键与 sessiond 宿主都走它。
package conversation

import (
	"strings"
	"sync"

	sessioncase "github.com/RedHuang-0622/seelex/application/session/state"
)

// StopDeps supplies the session reads/writes a stop needs. Every field is a
// host-owned seam (lock, unit lookup, child lookup); business ordering stays in
// StopApplication.
type StopDeps struct {
	ViewMu      *sync.RWMutex
	Lifecycle   func() (closed, draining bool)
	SessionUnit func(sessionID string) *sessioncase.SessionUnit
	Queue       *QueueApplication
	// ChildSessions 返回挂在某会话名下的**进程内**子会话单元（委派回退面）。
	// 跨进程子宿主不在这张表里——它们由板级 host.interrupt 级联暂停。
	ChildSessions func(sessionID string) []*sessioncase.SessionUnit
	Debug         func(format string, args ...any)
}

// StopResult 是一次急停做了什么（回执与日志用）。
type StopResult struct {
	// Cancelled 表示本会话当前回合被取消。
	Cancelled bool
	// Outcome 是队列两阶段的结果（hold / dropped，见 QueueApplication.StopQueueLocked）。
	Outcome StopOutcome
	// Children 是这次被暂停的进程内子会话数（只暂停，不杀）。
	Children int
}

// Acted 报告这次停止是否真的动了什么。三个分支任一成立即为真。
func (result StopResult) Acted() bool {
	return result.Cancelled || result.Outcome.Held || result.Outcome.Dropped || result.Children > 0
}

// StopApplication owns the stop use case.
type StopApplication struct{ deps StopDeps }

// NewStop constructs the stop application.
func NewStop(deps StopDeps) *StopApplication { return &StopApplication{deps: deps} }

// Stop 执行一次急停（自己取/放 ViewMu）。返回值 revision 非零表示可见投影变了，
// 调用方须在返回后调 Queue.AfterStop 发布（发布要读会话单元，不能持 ViewMu）。
//
// 顺序是语义：队列两阶段（hold / drop）与暂停位**先**落定，再取消本轮。
// 反过来，本轮收尾时 PromoteLocked 会把 pending 提升成下一轮——用户看到"停了又跑"。
//
// 暂停位对所有会话同等生效（含主会话，2026-12-03 用户裁决）：停止就是"把这个
// 会话连同上下文留着"，不按主会话/子代理分叉。
//
// requestID 只作参考（渲染层可能滞后一拍）：一个会话同时只有一个运行中回合，
// "停我看到在跑的那个"与"停本会话当前回合"是同一件事。
func (application *StopApplication) Stop(sessionID, requestID string, clearQueue bool) (StopResult, uint64) {
	var result StopResult
	sessionID = strings.TrimSpace(sessionID)
	if application == nil || sessionID == "" {
		return result, 0
	}
	application.deps.ViewMu.Lock()
	defer application.deps.ViewMu.Unlock()
	if application.deps.Lifecycle != nil {
		if closed, draining := application.deps.Lifecycle(); closed || draining {
			return result, 0
		}
	}
	unit := application.deps.SessionUnit(sessionID)
	outcome, revision := application.deps.Queue.StopQueueLocked(sessionID, unit, clearQueue)
	result.Outcome = outcome
	if unit != nil {
		chat := unit.ChatState()
		if chat.Running {
			if cancel := unit.CancelFunc(); cancel != nil {
				if requestID != "" && requestID != chat.RequestID && application.deps.Debug != nil {
					application.deps.Debug("stop request id %q is stale; cancelling current request %q of session %s",
						requestID, chat.RequestID, sessionID)
				}
				cancel()
				result.Cancelled = true
			}
		}
	}
	if application.deps.ChildSessions != nil {
		for _, child := range application.deps.ChildSessions(sessionID) {
			if child == nil || child.ID == sessionID {
				continue
			}
			// 子会话同样只暂停：队列 hold + 暂停位 + 取消当前回合；不自动重派。
			child.SetQueueHeld(true)
			child.SetPaused(true)
			if child.ChatState().Running {
				if cancel := child.CancelFunc(); cancel != nil {
					cancel()
				}
			}
			result.Children++
		}
	}
	return result, revision
}
