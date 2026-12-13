// residency.go —— 驻留事实的状态面与判据（包级说明与搬迁台账见 doc.go）。
//
// 它拥有的不变量只有一句：**这个会话此刻为什么不能被淘汰，而这条理由到底是
// 派生运行态还是盘上真相**。
//
// 边界（为什么它不是一个转发层）：
//   - 它持有板侧状态本身——五条"不可淘汰"理由的记账、盘上重建出来的 durable 身份、
//     待批卡的线上投影、冷启动重建读数。这些格子没有任何别的持有者；
//   - 它的判据是它自己写的：`Reasons` 的词表顺序与去重、未知理由的保守方向、
//     多张待批卡取哪一张（按 ID 字典序，可复现）、重建时"先 busy 再投影"的顺序；
//   - 它**不知道**连接、帧、写超时、路由表、监听端。命中"谁在承载这个会话"、
//     "把 host.lease_revoked 推给谁"这类问题一律返回不了——那些属于传输层与
//     板侧路由（boardunit）。所以它搬得走、也测得了（residency_test.go 只
//     import 本包与契约类型）。
//
// 与 server 的接法：`*server.Server` 持有一个 `*Residency`，把宿主上报的事件折进
// 这里读判据。方向只有 server → sessionunit（unit 绝不 import server）。
package sessionunit

import (
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// Options 是装配驻留 unit 的输入。
//
// 全部是端口，没有一个是实现：unit 不认识 store、不认识 backend，也不认识 server。
type Options struct {
	// Index 是会话索引（派生数据）。冷启动重建要靠它知道"有哪几条时间线要看"。
	// nil = 没有可重建的对象（重建会如实记一条失败读数，不假装成功）。
	Index apphub.SessionIndex
	// EventHistory is the read-only legacy event history used for migration and
	// orphan reconstruction. nil = this board has no legacy durable read source.
	EventHistory apphub.EventLogReader
	// Push 是观察者扇出面。nil = 审批事实只能落盘、无法推送（观察者下次 replay 补齐）。
	Push *apphub.Fanout
	// Now 注入时钟；nil 用 time.Now。
	Now func() time.Time
	// Logf 是日志去处；nil = 不输出。它只用于"失败必须出声"，不参与判定。
	Logf func(format string, args ...any)
}

// Residency 是一个板上全部**会话驻留事实**的持有者。零值不可用，用 New 装配。
//
// 唯一的一把锁（mu）保护三张表：易失记账（按会话）、盘上重建的 durable 身份、
// 冷启动重建读数。三者在原来的 server 里共用一把 busyMu，这里保持不变——
// 拆锁要动的是判据（比如"重建读数与记账是否同一时刻可见"），那是另一件事。
type Residency struct {
	opts Options

	mu              sync.Mutex
	busy            map[string]*sessionState
	durable         map[string]map[contracthub.BusyReason]map[string]struct{}
	lastFinishedJob map[string]contracthub.JobEventPayload
	lastTurn        map[string]dto.TurnStatus
	restore         BusyRestoreReport
}

// New 装配驻留 unit。它不做任何盘面 IO：重建由调用方在"开始服务之前"显式调 Restore。
func New(opts Options) *Residency {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Residency{opts: opts}
}

func (r *Residency) now() time.Time { return r.opts.Now() }

func (r *Residency) logf(format string, args ...any) {
	if r.opts.Logf == nil {
		return
	}
	r.opts.Logf(format, args...)
}

// ---- 五条"不可淘汰"理由的记账 ---------------------------------------------

// sessionState 是板侧对五条"不可淘汰"理由的记账。
//
// 每一格都必须有**真实来源**，不许"先记着以后接"：
//   - turns：turn.started / turn.completed|interrupted|failed 事件（D16：真实起止看事件）；
//   - declared：宿主心跳里的 busy_reasons（快照语义，10s 一次：短作业等不到它）；
//   - jobs：job.started / job.finished 事件（wi-p4-busy-durable：起跑即上报，
//     因此 3 秒的短作业也看得见；事实落盘，重启后可从盘重建）；
//   - approvals：host.approval.open / closed（**同时**落一条 approval.opened/closed
//     事件，重启后从盘重建：待批不能被一次重启忘掉）；
//   - subsessions：host.subsession.spawned / exited 的计数；
//   - 用户 pin 在索引行（PinReasons），不属于本结构（它要跨重启保留）。
type sessionState struct {
	turns     map[string]struct{}
	declared  map[contracthub.BusyReason]struct{}
	approvals map[string]struct{}
	jobs      map[string]struct{}
	// prompts 是待决项的**线上投影**（question/options/risk…），来源 host.approval.open。
	// 没有它，板子只记着"有个决策点开着"，驱动却渲染不出一张能拍板的卡——人只能
	// 看到"等你审批"四个字，那就还是黑盒。
	prompts     map[string]contracthub.InteractionView
	subsessions int
	// subsessionIDs 是**带身份**的子会话（按 sub_id 去重）。
	//
	// 为什么不能只留一个计数器：同一 `(session_id, sub_id)` 的重投会把这个数放大，
	// 于是"其实已经没子会话"的会话永远 busy、永远躲过 LRU。老宿主的形状（不带
	// sub_id）没有去重键，只能留在 subsessions 里按次数记——两种形状分开记，
	// 谁都不许冒充谁。
	subsessionIDs map[string]struct{}
}

func newSessionState() *sessionState {
	return &sessionState{
		turns:     make(map[string]struct{}),
		declared:  make(map[contracthub.BusyReason]struct{}),
		approvals: make(map[string]struct{}),
		jobs:      make(map[string]struct{}),
		prompts:   make(map[string]contracthub.InteractionView),

		subsessionIDs: make(map[string]struct{}),
	}
}

// state 取（或建）某会话的记账。
func (r *Residency) state(sessionID string) *sessionState {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.busy == nil {
		r.busy = make(map[string]*sessionState)
	}
	state := r.busy[sessionID]
	if state == nil {
		state = newSessionState()
		r.busy[sessionID] = state
	}
	return state
}

// NoteTurnEvent 把一条回合事件折成"是否还有回合在跑"。
//
// 只认事件，不认 board 侧的受理（accepted 只是受理，D16）：受理表在 turn.on 里，
// 它和"真的在跑"是两件事，混用会让一个卡住的宿主永远占着 LRU 名额。
func (r *Residency) NoteTurnEvent(sessionID, kind string, payload json.RawMessage) {
	var event struct {
		TurnID string `json:"turn_id"`
	}
	_ = json.Unmarshal(payload, &event)
	turnID := strings.TrimSpace(event.TurnID)
	if turnID == "" {
		turnID = "<unnamed>"
	}
	state := r.state(sessionID)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lastTurn == nil {
		r.lastTurn = make(map[string]dto.TurnStatus)
	}
	switch kind {
	case contracthub.HostEventTurnStarted:
		state.turns[turnID] = struct{}{}
		r.lastTurn[sessionID] = dto.TurnProgressing
	case contracthub.HostEventTurnCompleted:
		delete(state.turns, turnID)
		r.lastTurn[sessionID] = dto.TurnCompleted
	case contracthub.HostEventTurnInterrupted:
		delete(state.turns, turnID)
		r.lastTurn[sessionID] = dto.TurnInterrupted
	case contracthub.HostEventTurnFailed:
		delete(state.turns, turnID)
		r.lastTurn[sessionID] = dto.TurnFailed
	}
}

// LastTurnStatus 返回某会话最近一次回合事件推导出的回合状态（只读投影）。
func (r *Residency) LastTurnStatus(sessionID string) dto.TurnStatus {
	if r == nil {
		return dto.TurnUnknown
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastTurn[strings.TrimSpace(sessionID)]
}

// SetDeclared 用宿主上报的列表替换"宿主侧声明"的那一格（心跳语义 = 最新快照）。
func (r *Residency) SetDeclared(sessionID string, reasons []string) {
	state := r.state(sessionID)
	r.mu.Lock()
	defer r.mu.Unlock()
	state.declared = make(map[contracthub.BusyReason]struct{}, len(reasons))
	for _, raw := range reasons {
		reason := contracthub.BusyReason(strings.TrimSpace(raw))
		if !reason.IsKnown() {
			// 未知理由不猜语义：忽略它，但绝不因此把"忙"读成"闲"——
			// 未知理由在下面 Reasons 里按 busy 处理（保守方向）。
			continue
		}
		state.declared[reason] = struct{}{}
	}
}

// NoteApproval 打开/关闭一个审批决策点。
//
// 打开时只记运行态（盘上那条 `approval.opened` 由宿主侧的 emit 先落盘，
// 冷启动时自然会被折回来）；关闭时**同时**从 durable 那一格里摘掉——否则重启前
// 就答完的审批会在重启后又冒出来，把一个已经结案的决策点重新摆到人面前。
func (r *Residency) NoteApproval(sessionID, decisionID string, open bool) {
	state := r.state(sessionID)
	r.mu.Lock()
	if decisionID == "" {
		decisionID = "<unnamed>"
	}
	if open {
		state.approvals[decisionID] = struct{}{}
	} else {
		delete(state.approvals, decisionID)
		r.setDurableLocked(sessionID, contracthub.BusyReasonAwaitingApproval, decisionID, false)
	}
	r.mu.Unlock()
}

// NoteJob 记一个后台作业的起/止（来源：job.started / job.finished 事件，先落盘后到此）。
//
// 为什么要一条独立的上报口而不靠心跳：心跳是 10s 一次的快照，**短于一个心跳周期的
// 作业在控制板上完全看不见**（3 秒的后台命令跑完了，板子从没听说过它）。
func (r *Residency) NoteJob(sessionID, handle string, running bool) {
	state := r.state(sessionID)
	r.mu.Lock()
	if handle == "" {
		handle = "<unnamed>"
	}
	if running {
		state.jobs[handle] = struct{}{}
	} else {
		delete(state.jobs, handle)
	}
	r.setDurableLocked(sessionID, contracthub.BusyReasonBackgroundJobs, handle, running)
	r.mu.Unlock()
}

// NoteJobEvent 把一条宿主事件折成"是否还有作业在跑"（与 NoteTurnEvent 同一取向：
// 只认事件，不认任何受理回执）。job.finished 时顺带保存终态摘要供控制板读面消费。
func (r *Residency) NoteJobEvent(sessionID, kind string, payload json.RawMessage) {
	switch kind {
	case contracthub.HostEventJobStarted, contracthub.HostEventJobFinished:
	default:
		return
	}
	var event contracthub.JobEventPayload
	_ = json.Unmarshal(payload, &event)
	r.NoteJob(sessionID, event.Handle, kind == contracthub.HostEventJobStarted)
	if kind == contracthub.HostEventJobFinished && strings.TrimSpace(sessionID) != "" && strings.TrimSpace(event.Handle) != "" {
		r.mu.Lock()
		if r.lastFinishedJob == nil {
			r.lastFinishedJob = make(map[string]contracthub.JobEventPayload)
		}
		r.lastFinishedJob[sessionID] = event
		r.mu.Unlock()
	}
}

// LastFinishedJob 返回某会话最近一次收口的后台作业终态载荷（只读投影）。
func (r *Residency) LastFinishedJob(sessionID string) (contracthub.JobEventPayload, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ev, ok := r.lastFinishedJob[strings.TrimSpace(sessionID)]
	return ev, ok
}

// setDurableLocked 在 durable 记账里加/摘一个身份（调用方必须已持有 mu）。
func (r *Residency) setDurableLocked(sessionID string, reason contracthub.BusyReason, key string, open bool) {
	if !open {
		if reasons, ok := r.durable[sessionID]; ok {
			if keys, ok := reasons[reason]; ok {
				delete(keys, key)
				if len(keys) == 0 {
					delete(reasons, reason)
				}
			}
			if len(reasons) == 0 {
				delete(r.durable, sessionID)
			}
		}
		return
	}
	if r.durable == nil {
		r.durable = make(map[string]map[contracthub.BusyReason]map[string]struct{})
	}
	reasons := r.durable[sessionID]
	if reasons == nil {
		reasons = make(map[contracthub.BusyReason]map[string]struct{})
		r.durable[sessionID] = reasons
	}
	keys := reasons[reason]
	if keys == nil {
		keys = make(map[string]struct{})
		reasons[reason] = keys
	}
	keys[key] = struct{}{}
}

// DurableKeys 返回某会话某个理由下"从盘面重建的身份"（审批 ID / 作业句柄，按字典序）。
//
// 它是判据与运维读面：板子说"这个会话在等审批"，就要能说出**等的是哪一笔**。
func (r *Residency) DurableKeys(sessionID string, reason contracthub.BusyReason) []string {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	keys := r.durable[sessionID][reason]
	out := make([]string, 0, len(keys))
	for key := range keys {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

// ApprovalCount 数会话当前未结案的审批：运行期记账（host.approval.open 之后尚未
// closed 的那一任宿主的事实）与盘上重建身份（跨重启仍开着的审批）的**并集**。
//
// 为什么是并集：两张表各自代表一段时间——运行期表覆盖"这一任宿主开着并结了案的"，
// durable 表覆盖"上一任宿主开着、没等到结案就退场的"。任一表里有 ID 就说明这张卡
// 仍然算数（`Reasons` 用的也是同一条并集判据）。
func (r *Residency) ApprovalCount(sessionID string) int {
	if r == nil {
		return 0
	}
	seen := make(map[string]struct{})
	r.mu.Lock()
	if state := r.busy[sessionID]; state != nil {
		for decisionID := range state.approvals {
			seen[decisionID] = struct{}{}
		}
	}
	for decisionID := range r.durable[sessionID][contracthub.BusyReasonAwaitingApproval] {
		seen[decisionID] = struct{}{}
	}
	r.mu.Unlock()
	return len(seen)
}

// NoteSubsession 记一次子会话的生/灭（**老宿主口径**：只按次数，没有去重键）。
func (r *Residency) NoteSubsession(sessionID string, spawned bool) {
	state := r.state(sessionID)
	r.mu.Lock()
	defer r.mu.Unlock()
	if spawned {
		state.subsessions++
		return
	}
	if state.subsessions > 0 {
		state.subsessions--
	}
}

// NoteSubsessionIdentified 按 sub_id 记账（新宿主口径）：重复 spawned 不放大、
// 重复 exited 不会把别人的那一格减掉。
func (r *Residency) NoteSubsessionIdentified(sessionID, subID string, spawned bool) {
	if subID == "" {
		return
	}
	state := r.state(sessionID)
	r.mu.Lock()
	defer r.mu.Unlock()
	if state.subsessionIDs == nil {
		state.subsessionIDs = make(map[string]struct{})
	}
	if spawned {
		state.subsessionIDs[subID] = struct{}{}
		return
	}
	delete(state.subsessionIDs, subID)
}

// Clear 在宿主退场后清掉易失记账（回合/审批/子会话属于"那一任宿主的事实"）。
// 用户 pin 不清：它写在索引行里，语义上属于人。
func (r *Residency) Clear(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.busy, sessionID)
}

// Reasons 汇总某会话当前的"不可淘汰"理由（按 D14 词表顺序，去重）。
func (r *Residency) Reasons(sessionID string, entry contracthub.SessionEntry) []contracthub.BusyReason {
	seen := make(map[contracthub.BusyReason]struct{}, len(contracthub.BusyReasons()))
	r.mu.Lock()
	if state := r.busy[sessionID]; state != nil {
		if len(state.turns) > 0 {
			seen[contracthub.BusyReasonTurnActive] = struct{}{}
		}
		for reason := range state.declared {
			seen[reason] = struct{}{}
		}
		if len(state.approvals) > 0 {
			seen[contracthub.BusyReasonAwaitingApproval] = struct{}{}
		}
		if len(state.jobs) > 0 {
			seen[contracthub.BusyReasonBackgroundJobs] = struct{}{}
		}
		// subsession_alive 改由图索引推导（plan §4.6 #7 / §5.2 #9），不再读进程内子会话计数。
	}
	// 盘上重建的那一格：宿主退场/板重启之后仍然成立的事实（未结案的审批与作业）。
	for reason, keys := range r.durable[sessionID] {
		if len(keys) > 0 {
			seen[reason] = struct{}{}
		}
	}
	r.mu.Unlock()
	for _, reason := range entry.BusyReasons {
		if reason.IsKnown() {
			seen[reason] = struct{}{}
		}
	}
	for _, reason := range entry.PinReasons {
		if reason.IsKnown() {
			seen[reason] = struct{}{}
		}
	}
	out := make([]contracthub.BusyReason, 0, len(seen))
	for _, reason := range contracthub.BusyReasons() {
		if _, ok := seen[reason]; ok {
			out = append(out, reason)
		}
	}
	return out
}

// ---- 待批卡的线上投影 -----------------------------------------------------

// NotePrompt 记下一个待决项的线上投影（host.approval.open 带来）。
func (r *Residency) NotePrompt(sessionID, decisionID string, view *contracthub.InteractionView) {
	if view == nil {
		return
	}
	prompt := *view
	if strings.TrimSpace(prompt.ID) == "" {
		prompt.ID = decisionID
	}
	state := r.state(sessionID)
	r.mu.Lock()
	defer r.mu.Unlock()
	if state.prompts == nil {
		state.prompts = make(map[string]contracthub.InteractionView)
	}
	state.prompts[prompt.ID] = prompt
}

// ClearPrompt 结案一个待决项。
func (r *Residency) ClearPrompt(sessionID, decisionID string) {
	state := r.state(sessionID)
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(state.prompts, decisionID)
}

// PendingPrompt 取会话当前待决项（驱动渲染审批面的唯一来源）。
//
// 多个待决项时按 ID 字典序取第一个：**不确定**比"随便挑一个让人拍板"更危险，
// 所以顺序是稳定的、可复现的（不是 map 迭代顺序）。
func (r *Residency) PendingPrompt(sessionID string) *contracthub.InteractionView {
	state := r.state(sessionID)
	r.mu.Lock()
	defer r.mu.Unlock()
	var chosen string
	for id := range state.prompts {
		if chosen == "" || id < chosen {
			chosen = id
		}
	}
	if chosen == "" {
		return nil
	}
	prompt := state.prompts[chosen]
	return &prompt
}

// Prompt 取指定待决项；不存在返回 nil。
func (r *Residency) Prompt(sessionID, decisionID string) *contracthub.InteractionView {
	state := r.state(sessionID)
	r.mu.Lock()
	defer r.mu.Unlock()
	prompt, ok := state.prompts[decisionID]
	if !ok {
		return nil
	}
	return &prompt
}
