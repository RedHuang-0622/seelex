package assemble

// runtime_fork_state.go 鈥斺€?"鍚屼竴浼氳瘽鏈?subagents_dispatch 鍦ㄨ窇鍚?鐨勮鏁拌鍥俱€?// 浠?runtime.go 鍒囧嚭鏉ュ彧涓鸿閭ｄ釜鏂囦欢鍥炲埌浣撶Н棰勭畻鍐咃紝閫昏緫涓庢敞閲婁竴瀛楁湭鏀广€?// ForkBegin 标记某会话进入 subagents_dispatch 执行（可嵌套，计数 +1）。
func (r *Runtime) ForkBegin(sessionID string) {
	if r == nil || sessionID == "" {
		return
	}
	r.forkMu.Lock()
	if r.forkActive == nil {
		r.forkActive = map[string]int{}
	}
	r.forkActive[sessionID]++
	r.forkMu.Unlock()
}

// ForkEnd 结束某会话的一次 fork 执行（计数 -1）。
func (r *Runtime) ForkEnd(sessionID string) {
	if r == nil || sessionID == "" {
		return
	}
	r.forkMu.Lock()
	if count := r.forkActive[sessionID]; count > 1 {
		r.forkActive[sessionID] = count - 1
	} else {
		delete(r.forkActive, sessionID)
	}
	r.forkMu.Unlock()
}

// ForkInFlight 报告指定会话当前是否有 subagents_dispatch 正在执行。
//
// "在飞"有两段（2026-10-01 作业化之后）：**派发那一刻**（`forkSubagentsHandler` 的
// ForkBegin/ForkEnd 包住的那一段）与**这一批子代理作业还在跑**的那一段。只数前一段
// 会让 application 侧"fork 期间禁止同会话继续对话"（`ErrForkRunningChat`）静默失效——
// 派发立刻返回，计数当场归零，而子代理其实还在同一个会话里跑。
func (r *Runtime) ForkInFlight(sessionID string) bool {
	if r == nil || sessionID == "" {
		return false
	}
	r.forkMu.Lock()
	dispatched := r.forkActive[sessionID] > 0
	r.forkMu.Unlock()
	if dispatched {
		return true
	}
	if r.scopedTools == nil {
		return false
	}
	return r.scopedTools.RunningSubagentJobsFor(sessionID) > 0
}
