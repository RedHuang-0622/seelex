package registry

// child_sessions_completion.go — 下级会话终态到自动回填的投影面。
//
// 下级会话由 hub 拉起、活在独立进程里，不登记在父进程的本地 async 作业表里；
// 这里从对账缓存（childSessionRows）导出两条窄能力：
//   - ChildSessionRunsSnapshot：已到终态的下级记录（CompletionApplication 的第二来源）；
//   - ChildSessionActivityEvents / ChildSessionsActive：派发/追问成功后的唤醒信号与
//     观察者判断是否继续对账的依据。
//
// 判据复用 childOutputAsyncState（与 job_output 下级分支同一份状态归一），不另写词表。

import (
	"sort"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// snapshot 返回全部上级会话键下的下级名册副本（只读；供终态对账投影用）。
func (c *childSessionRows) snapshot() map[string][]ChildSession {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string][]ChildSession, len(c.rows))
	for parentID, rows := range c.rows {
		list := make([]ChildSession, 0, len(rows))
		for _, child := range rows {
			list = append(list, child)
		}
		out[parentID] = list
	}
	return out
}

// activityChannel 懒建并返回"下级会话有新工作在途"的唤醒信号口（容量 1 + latest-wins）。
func (c *childSessionRows) activityChannel() chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.activity == nil {
		c.activity = make(chan struct{}, 1)
	}
	return c.activity
}

// notifyChildActivity 通知装配层"下级会话有新工作在途"（非阻塞 latest-wins）。
func (r *Router) notifyChildActivity() {
	if r == nil {
		return
	}
	channel := r.children.activityChannel()
	select {
	case channel <- struct{}{}:
	default:
	}
}

// ChildSessionActivityEvents 返回下级会话活动信号口（派发/追问成功各发一次）。
func (r *Router) ChildSessionActivityEvents() <-chan struct{} {
	if r == nil {
		return nil
	}
	return r.children.activityChannel()
}

// childSessionCompletionState 把下级会话最近回合状态归一到作业终态词表；ok=false
// 表示还没有终态（未开跑/进行中/未知），不参与自动回填。
func childSessionCompletionState(child ChildSession) (dto.AsyncState, bool) {
	raw := strings.TrimSpace(child.LastTurnState)
	if raw == "" {
		return dto.AsyncStateUnknown, false
	}
	state := childOutputAsyncState(raw)
	switch state {
	case dto.AsyncStateDone, dto.AsyncStateFailed, dto.AsyncStateKilled:
		return state, true
	default:
		return state, false
	}
}

// ChildSessionsActive 报告最近一次对账缓存里是否还有未到终态的下级会话
// （装配层完成观察者据此决定是否继续按节奏对账）。
func (r *Router) ChildSessionsActive() bool {
	if r == nil {
		return false
	}
	for _, rows := range r.children.snapshot() {
		for _, child := range rows {
			if _, terminal := childSessionCompletionState(child); !terminal {
				return true
			}
		}
	}
	return false
}

// ChildSessionRunsSnapshot 把缓存中已到终态的下级会话投影成作业记录，供应用层
// 自动回填（CompletionApplication 的第二来源）。未到终态的下级不出现——它们的
// 缺席同时会清掉自动回填的幂等账，让下一次 job_send 完成能够再次触发。
func (r *Router) ChildSessionRunsSnapshot() []dto.AsyncRunRecord {
	if r == nil {
		return nil
	}
	var out []dto.AsyncRunRecord
	for parentID, rows := range r.children.snapshot() {
		for _, child := range rows {
			state, terminal := childSessionCompletionState(child)
			if !terminal {
				continue
			}
			out = append(out, dto.AsyncRunRecord{
				SessionID:   parentID,
				Handle:      child.SessionID,
				Kind:        "child_session",
				State:       state,
				Description: child.Title,
				Notified:    true,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SessionID != out[j].SessionID {
			return out[i].SessionID < out[j].SessionID
		}
		return out[i].Handle < out[j].Handle
	})
	return out
}
