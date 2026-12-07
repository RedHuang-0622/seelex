package registry

import (
	"sort"
	"time"
)

// 本文件是**作业生命周期上报口**（wi-p4-busy-durable）：作业起跑与收口各产生一条
// 事实，供装配层把它送进会话时间线（`job.started` / `job.finished`）。
//
// 为什么需要它：控制板上的 `background_jobs` 之前只有一条上报口——10 秒一次的心跳里
// 的 `busy_reasons` 快照。于是**短于一个心跳周期的作业在控制板上完全看不见**：
// 3 秒的后台命令跑完了，板子从没听说过它。心跳还是快照语义（每次覆盖），一旦丢一次
// 心跳就会永远忙——这不是"上报"，这是"猜"。
//
// 这里只做**事实的观察口**（纯通知，不改变登记表状态）：
//   - 起跑：`beginJob` 登记成功、执行体即将启动（Running=true）；
//   - 收口：`finish` 完成终态迁移（Running=false，终态只由执行体判定）。
//
// 三条纪律：
//  1. **在登记表锁之外调用**：观察者是装配层的上报代码（会走网络），把它放进临界区
//     等于用一条远端调用按住整张作业表；
//  2. 观察者 panic 不得影响作业：上报是观察面，作业是执行面；
//  3. 顺序由调用方保证（同一把串行锁），起跑必须先于收口落到时间线上。

// JobEvent 是作业生命周期的一条事实。
type JobEvent struct {
	// Handle 是作业句柄（与 bg_manage 的 handle 同一字面量）。
	Handle string
	// Kind = process | inline | subagent（决定它是什么执行体）。
	Kind string
	// SessionID 是它的归属会话（上报口按它会话过滤）。
	SessionID string
	// Title 是派发时那句话（给人看的"它在干什么"）。
	Title string
	// Running = true：刚派发成功；false：已到终态（finish 完成）。
	Running bool
	// State / ExitCode / Summary 在 Running == false 时携带执行体判定的终态事实。
	State    string
	ExitCode int
	Summary  string
	// At 是事实发生时刻（观察口自己的时间，不是落盘序号）。
	At time.Time
}

// SetJobObserver 注册作业生命周期观察者（起/止各一次）。
//
// nil 表示注销。重复注册覆盖（装配面只有一个上报口，不需要观察者列表）。
func (r *Router) SetJobObserver(observer func(JobEvent)) {
	if r == nil || r.async == nil {
		return
	}
	r.async.setJobObserver(observer)
}

// SetJobRetireHook 注册**销项**之后的回调（`bg_manage(op=done)` 成功那一刻），nil = 注销。
//
// 与 `SetJobObserver` 的分工：观察者盯"起/止"（作业还在不在跑），这条盯"结清"（人已经
// 确认收到这一行）。子代理面据此回收节点记录——收口（finish）不删，销项（retire）才删，
// 于是正文与记录的索引在主 agent 真可能去读的整段时间里都在。
func (r *Router) SetJobRetireHook(hook func(JobEvent)) {
	if r == nil {
		return
	}
	r.retireMu.Lock()
	r.retireHook = hook
	r.retireMu.Unlock()
}

// notifyJobRetired 在销项成功后广播一次（回调 panic 不得影响销项本身：销项是登记表的
// 状态迁移，回收是它的下游）。
func (r *Router) notifyJobRetired(event JobEvent) {
	if r == nil {
		return
	}
	r.retireMu.RLock()
	hook := r.retireHook
	r.retireMu.RUnlock()
	if hook == nil {
		return
	}
	defer func() { _ = recover() }()
	hook(event)
}

// RunningJobsFor 返回某会话当前在跑的作业（重连/注册后**补报**用）。
//
// 补报存在的理由与审批一致：宿主重连（或板重启后宿主重连）时，"我名下还有哪些
// 作业没收口"只有宿主知道；不补报，板子就只能等下一次心跳，或者永远不知道。
func (r *Router) RunningJobsFor(sessionID string) []JobEvent {
	if r == nil || r.async == nil || sessionID == "" {
		return nil
	}
	return r.async.runningJobs(sessionID)
}

// setJobObserver 写入观察者（nil = 注销）。
func (g *asyncRegistry) setJobObserver(observer func(JobEvent)) {
	g.mu.Lock()
	g.jobObserver = observer
	g.mu.Unlock()
}

// notifyJob 在**锁外**把一条生命周期事实交给观察者。
//
// 观察者是外部代码（上报口），它的失败/panic 不属于作业状态机：这里只兜住 panic，
// 不让一次上报把执行体的收尾打断。
func (g *asyncRegistry) notifyJob(event JobEvent) {
	g.mu.Lock()
	observer := g.jobObserver
	g.mu.Unlock()
	if observer == nil {
		return
	}
	if event.At.IsZero() {
		event.At = time.Now()
	}
	defer func() { _ = recover() }()
	observer(event)
}

// runningJobs 快照某会话在跑的作业（按派发序，确定性）。
func (g *asyncRegistry) runningJobs(sessionID string) []JobEvent {
	g.mu.Lock()
	defer g.mu.Unlock()
	seqs := make(map[string]int, len(g.runs))
	runs := make(map[string]asyncRun, len(g.runs))
	for handle, run := range g.runs {
		if run.sessionID != sessionID || run.state != asyncStateRunning {
			continue
		}
		seqs[handle] = run.seq
		runs[handle] = *run
	}
	handles := make([]string, 0, len(runs))
	for handle := range runs {
		handles = append(handles, handle)
	}
	// 派发序（seq 升序）：句柄文本的字典序不成立（bt-10 排在 bt-2 前）。
	sort.Slice(handles, func(i, j int) bool { return seqs[handles[i]] < seqs[handles[j]] })
	out := make([]JobEvent, 0, len(handles))
	for _, handle := range handles {
		run := runs[handle]
		out = append(out, JobEvent{
			Handle: run.handle, Kind: run.kind, SessionID: run.sessionID,
			Title: run.description, Running: true, At: run.startedAt,
		})
	}
	return out
}
