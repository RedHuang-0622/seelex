package session

import (
	"errors"
	"strings"
	"sync"
)

// ResumeState describes the current session-selection branch.
type ResumeState struct {
	Hot bool
	// AsyncLoad 报告目标的**装载**能不能丢后台：能 → 立刻回视图、内容随后到；
	// 不能 → 同步装载，返回时内容已就绪。
	//
	// 判据（装配层给）：目标自己在跑，或它仍在内容 LRU 窗口里。真冷（已出窗口）
	// 走同步——这一步本来就要等磁盘，等是诚实的。
	AsyncLoad bool
	Restoring bool
	Previous  string
}

// ResumeDeps supplies transition, hot/cold and recovery callbacks.
type ResumeDeps struct {
	TransitionForSession      func(sessionID string) sync.Locker
	Snapshot                  func(sessionID string) ResumeState
	PointViewAtRestoringShell func(sessionID string) bool
	HotAttach                 func(sessionID string, epoch uint64) error
	MarkViewIntent            func(sessionID string) uint64
	BeginAsyncRestore         func(sessionID string) (uint64, error)
	ResumeColdInBackground    func(sessionID, previousID string, epoch uint64)
	ResumeCold                func(sessionID string, epoch uint64) error
	HandleFailure             func(sessionID, previousID string, epoch uint64, cause error)
}

// ResumeApplication owns the top-level session-selection branch.
type ResumeApplication struct {
	deps ResumeDeps
}

// NewResume constructs the session resume application.
func NewResume(deps ResumeDeps) *ResumeApplication {
	return &ResumeApplication{deps: deps}
}

// Resume selects hot, restoring or cold loading for a session.
func (application *ResumeApplication) Resume(sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return errors.New("session ID is required")
	}
	transition := application.deps.TransitionForSession(sessionID)
	transition.Lock()
	state := application.deps.Snapshot(sessionID)

	if state.Restoring {
		transition.Unlock()
		if application.deps.PointViewAtRestoringShell(sessionID) {
			return nil
		}
		// 装载已收口 → 改走热挂载：同样领一个序号参与 CAS（未装配时按 0 交回，
		// 由挂载段决定；生产装配恒非 nil）。
		var epoch uint64
		if application.deps.MarkViewIntent != nil {
			epoch = application.deps.MarkViewIntent(sessionID)
		}
		return application.deps.HotAttach(sessionID, epoch)
	}
	if state.Hot {
		// 领一个**全局**视图序号再放锁：之后若有人请求切到别处，这个号就不再是最新的，
		// 挂载段的 CAS 会拒绝把视图指过来（视图归属只有"最后一次请求"算数）。
		epoch := application.deps.MarkViewIntent(sessionID)
		transition.Unlock()
		return application.deps.HotAttach(sessionID, epoch)
	}
	epoch, err := application.deps.BeginAsyncRestore(sessionID)
	transition.Unlock()
	if err != nil {
		return err
	}
	if state.AsyncLoad {
		application.deps.ResumeColdInBackground(sessionID, state.Previous, epoch)
		return nil
	}
	if err := application.deps.ResumeCold(sessionID, epoch); err != nil {
		application.deps.HandleFailure(sessionID, state.Previous, epoch, err)
		return err
	}
	return nil
}
