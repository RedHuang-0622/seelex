package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 LRU 淘汰 / 唤醒 / Busy 判定的**执行面**（wi-p3-lru）：
//   - 判定交给 application/hub.SelectEvictions（纯函数，单测在那边）；
//   - 这里只做副作用：drain → 等 drained/deregister → 释放写权 → 置 dormant；
//   - 唤醒走 HostLauncher 端口，**Launch 成功不等于已可用**：还要等这条会话
//     重新出现在路由表里（host.register 拿到租约才算数）。
//
// 三条纪律（判据直接测它们）：
//  1. LastActiveAt 只由**真实活动**写：回合开始 / 事件 append / 宿主注册 / 驱动发起回合。
//     心跳不写（心跳只续租），session.list / board.state 不写（轮询会污染淘汰策略）。
//  2. Busy 的会话绝不淘汰：五条理由任一存在即跳过，宁可活宿主数超过 MaxLiveHosts。
//  3. 淘汰必须先落盘再退：drain 让宿主把尾刷完并上报 drained{acked_seq}，
//     没等到就 kill（kill 之后租约交 TTL，绝不做"我猜它写完了"）。

// 本地失败判据（不进 13 个协议码）。
var (
	// ErrNoLauncher 表示本板不知道 sessiond 在哪：唤醒无从谈起。
	ErrNoLauncher = errors.New("hub/server: 未装配宿主启动器（HostLauncher 为空）")
	// ErrWakeTimeout 表示 Launch 发出去了，但宿主没在期限内 host.register。
	ErrWakeTimeout = errors.New("hub/server: 唤醒后宿主未在期限内注册")
)

// SessionBusyError 是"这条会话不可淘汰"的结构化拒绝（session.evict 用它回答原因）。
type SessionBusyError struct {
	SessionID string
	Reasons   []contracthub.BusyReason
}

func (e *SessionBusyError) Error() string {
	names := make([]string, 0, len(e.Reasons))
	for _, reason := range e.Reasons {
		names = append(names, string(reason))
	}
	return fmt.Sprintf("hub/server: 会话 %q 正忙（%s），不淘汰", e.SessionID, strings.Join(names, ","))
}

// EvictionRecord 是一次淘汰的观察面（判据 1/5 的证据：淘汰了谁、为什么、哪一任宿主）。
type EvictionRecord struct {
	SessionID    string               `json:"session_id"`
	Cause        apphub.EvictionCause `json:"cause"`
	Epoch        uint64               `json:"epoch"`
	AckedSeq     uint64               `json:"acked_seq"`
	LastActiveAt time.Time            `json:"last_active_at"`
	At           time.Time            `json:"at"`
	// Drained 为 true 表示宿主自己上报了 drained（优雅收尾），false 表示走了 kill。
	Drained bool `json:"drained"`
	// IdleFor 是淘汰时"已经空闲多久"（运维读数；轮询不计入活动才可能变大）。
	IdleFor time.Duration `json:"idle_for"`
}

// Evictions 返回淘汰记录（按发生顺序；测试与运维读面）。
func (s *Server) Evictions() []EvictionRecord {
	s.evictMu.Lock()
	defer s.evictMu.Unlock()
	out := make([]EvictionRecord, len(s.evictions))
	copy(out, s.evictions)
	return out
}

// wakeRecords 返回唤醒（拉起新宿主）的观察面。
func (s *Server) WakeRecords() []WakeRecord {
	s.evictMu.Lock()
	defer s.evictMu.Unlock()
	out := make([]WakeRecord, len(s.wakes))
	copy(out, s.wakes)
	return out
}

// WakeRecord 是一次唤醒的事实（本进程拉着谁起来、拿到的第几任租约）。
type WakeRecord struct {
	SessionID string    `json:"session_id"`
	Reason    string    `json:"reason"`
	Epoch     uint64    `json:"epoch"`
	PID       int       `json:"pid"`
	At        time.Time `json:"at"`
}

// ---- Busy 记账 -------------------------------------------------------------

// sessionBusyState 是板侧对五条"不可淘汰"理由的记账。
//
// 每一格都必须有**真实来源**，不许"先记着以后接"：
//   - Turns：turn.started / turn.completed|interrupted|failed 事件（D16：真实起止看事件）；
//   - Declared：宿主心跳里的 busy_reasons（快照语义，10s 一次：短作业等不到它）；
//   - Jobs：job.started / job.finished 事件（wi-p4-busy-durable：起跑即上报，
//     因此 3 秒的短作业也看得见；事实落盘，重启后可从盘重建）；
//   - Approvals：host.approval.open / closed（**同时**落一条 approval.opened/closed
//     事件，重启后从盘重建：待批不能被一次重启忘掉）；
//   - Subessions：host.subsession.spawned / exited 的计数；
//   - 用户 pin 在索引行（PinReasons），不属于本结构（它要跨重启保留）。
type sessionBusyState struct {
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

func newSessionBusyState() *sessionBusyState {
	return &sessionBusyState{
		turns:     make(map[string]struct{}),
		declared:  make(map[contracthub.BusyReason]struct{}),
		approvals: make(map[string]struct{}),
		jobs:      make(map[string]struct{}),
		prompts:   make(map[string]contracthub.InteractionView),

		subsessionIDs: make(map[string]struct{}),
	}
}

// busyState 取（或建）某会话的记账。
func (s *Server) busyState(sessionID string) *sessionBusyState {
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	if s.busy == nil {
		s.busy = make(map[string]*sessionBusyState)
	}
	state := s.busy[sessionID]
	if state == nil {
		state = newSessionBusyState()
		s.busy[sessionID] = state
	}
	return state
}

// noteTurnEvent 把一条回合事件折成"是否还有回合在跑"。
//
// 只认事件，不认 board 侧的受理（accepted 只是受理，D16）：受理表在 turn.on 里，
// 它和"真的在跑"是两件事，混用会让一个卡住的宿主永远占着 LRU 名额。
func (s *Server) noteTurnEvent(sessionID, kind string, payload json.RawMessage) {
	var event struct {
		TurnID string `json:"turn_id"`
	}
	_ = json.Unmarshal(payload, &event)
	turnID := strings.TrimSpace(event.TurnID)
	if turnID == "" {
		turnID = "<unnamed>"
	}
	state := s.busyState(sessionID)
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	switch kind {
	case contracthub.HostEventTurnStarted:
		state.turns[turnID] = struct{}{}
	case contracthub.HostEventTurnCompleted, contracthub.HostEventTurnInterrupted, contracthub.HostEventTurnFailed:
		delete(state.turns, turnID)
	}
}

// setDeclaredBusy 用宿主上报的列表替换"宿主侧声明"的那一格（心跳语义 = 最新快照）。
func (s *Server) setDeclaredBusy(sessionID string, reasons []string) {
	state := s.busyState(sessionID)
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	state.declared = make(map[contracthub.BusyReason]struct{}, len(reasons))
	for _, raw := range reasons {
		reason := contracthub.BusyReason(strings.TrimSpace(raw))
		if !reason.IsKnown() {
			// 未知理由不猜语义：忽略它，但绝不因此把"忙"读成"闲"——
			// 未知理由在下面 busyReasonsOf 里按 busy 处理（保守方向）。
			continue
		}
		state.declared[reason] = struct{}{}
	}
}

// noteApproval 打开/关闭一个审批决策点。
//
// 打开时只记运行态（盘上那条 `approval.opened` 由 handleHostApprovalOpen 先落盘，
// 冷启动时自然会被折回来）；关闭时**同时**从 durable 那一格里摘掉——否则重启前
// 就答完的审批会在重启后又冒出来，把一个已经结案的决策点重新摆到人面前。
func (s *Server) noteApproval(sessionID, decisionID string, open bool) {
	state := s.busyState(sessionID)
	s.busyMu.Lock()
	if decisionID == "" {
		decisionID = "<unnamed>"
	}
	if open {
		state.approvals[decisionID] = struct{}{}
	} else {
		delete(state.approvals, decisionID)
		s.setDurableBusyLocked(sessionID, contracthub.BusyReasonAwaitingApproval, decisionID, false)
	}
	s.busyMu.Unlock()
}

// noteJob 记一个后台作业的起/止（来源：job.started / job.finished 事件，先落盘后到此）。
//
// 为什么要一条独立的上报口而不靠心跳：心跳是 10s 一次的快照，**短于一个心跳周期的
// 作业在控制板上完全看不见**（3 秒的后台命令跑完了，板子从没听说过它）。
func (s *Server) noteJob(sessionID, handle string, running bool) {
	state := s.busyState(sessionID)
	s.busyMu.Lock()
	if handle == "" {
		handle = "<unnamed>"
	}
	if running {
		state.jobs[handle] = struct{}{}
	} else {
		delete(state.jobs, handle)
	}
	s.setDurableBusyLocked(sessionID, contracthub.BusyReasonBackgroundJobs, handle, running)
	s.busyMu.Unlock()
}

// noteJobEvent 把一条宿主事件折成"是否还有作业在跑"（与 noteTurnEvent 同一取向：
// 只认事件，不认任何受理回执）。
func (s *Server) noteJobEvent(sessionID, kind string, payload json.RawMessage) {
	switch kind {
	case contracthub.HostEventJobStarted, contracthub.HostEventJobFinished:
	default:
		return
	}
	var event contracthub.JobEventPayload
	_ = json.Unmarshal(payload, &event)
	s.noteJob(sessionID, event.Handle, kind == contracthub.HostEventJobStarted)
}

// setDurableBusyLocked 在 durable 记账里加/摘一个身份（调用方必须已持有 busyMu）。
func (s *Server) setDurableBusyLocked(sessionID string, reason contracthub.BusyReason, key string, open bool) {
	if !open {
		if reasons, ok := s.busyDurable[sessionID]; ok {
			if keys, ok := reasons[reason]; ok {
				delete(keys, key)
				if len(keys) == 0 {
					delete(reasons, reason)
				}
			}
			if len(reasons) == 0 {
				delete(s.busyDurable, sessionID)
			}
		}
		return
	}
	if s.busyDurable == nil {
		s.busyDurable = make(map[string]map[contracthub.BusyReason]map[string]struct{})
	}
	reasons := s.busyDurable[sessionID]
	if reasons == nil {
		reasons = make(map[contracthub.BusyReason]map[string]struct{})
		s.busyDurable[sessionID] = reasons
	}
	keys := reasons[reason]
	if keys == nil {
		keys = make(map[string]struct{})
		reasons[reason] = keys
	}
	keys[key] = struct{}{}
}

// DurableBusyKeys 返回某会话某个理由下"从盘面重建的身份"（审批 ID / 作业句柄，按字典序）。
//
// 它是判据与运维读面：板子说"这个会话在等审批"，就要能说出**等的是哪一笔**。
func (s *Server) DurableBusyKeys(sessionID string, reason contracthub.BusyReason) []string {
	if s == nil {
		return nil
	}
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	keys := s.busyDurable[sessionID][reason]
	out := make([]string, 0, len(keys))
	for key := range keys {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

// noteSubsession 记一次子会话的生/灭（**老宿主口径**：只按次数，没有去重键）。
func (s *Server) noteSubsession(sessionID string, spawned bool) {
	state := s.busyState(sessionID)
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	if spawned {
		state.subsessions++
		return
	}
	if state.subsessions > 0 {
		state.subsessions--
	}
}

// noteSubsessionIdentified 按 sub_id 记账（新宿主口径）：重复 spawned 不放大、
// 重复 exited 不会把别人的那一格减掉。
func (s *Server) noteSubsessionIdentified(sessionID, subID string, spawned bool) {
	if subID == "" {
		return
	}
	state := s.busyState(sessionID)
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	if state.subsessionIDs == nil {
		state.subsessionIDs = make(map[string]struct{})
	}
	if spawned {
		state.subsessionIDs[subID] = struct{}{}
		return
	}
	delete(state.subsessionIDs, subID)
}

// clearBusy 在宿主退场后清掉易失记账（回合/审批/子会话属于"那一任宿主的事实"）。
// 用户 pin 不清：它写在索引行里，语义上属于人。
func (s *Server) clearBusy(sessionID string) {
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	delete(s.busy, sessionID)
}

// busyReasonsOf 汇总某会话当前的"不可淘汰"理由（按 D14 词表顺序，去重）。
func (s *Server) busyReasonsOf(sessionID string, entry contracthub.SessionEntry) []contracthub.BusyReason {
	seen := make(map[contracthub.BusyReason]struct{}, len(contracthub.BusyReasons()))
	s.busyMu.Lock()
	if state := s.busy[sessionID]; state != nil {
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
		if state.subsessions > 0 || len(state.subsessionIDs) > 0 {
			seen[contracthub.BusyReasonSubsessionAlive] = struct{}{}
		}
	}
	// 盘上重建的那一格：宿主退场/板重启之后仍然成立的事实（未结案的审批与作业）。
	for reason, keys := range s.busyDurable[sessionID] {
		if len(keys) > 0 {
			seen[reason] = struct{}{}
		}
	}
	s.busyMu.Unlock()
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

// ---- 真实活动 -------------------------------------------------------------

// noteActivity 是**唯一**写 LastActiveAt 的地方。
//
// 调用点只有真实活动（宿主注册 / 事件 append / 驱动发起回合）。任何读面
// （session.list / board.state / session.pin 回执）都不许调它——轮询会摸新
// LastActiveAt，让空闲会话永远不被淘汰（D13 的最隐蔽一条）。
func (s *Server) noteActivity(ctx context.Context, sessionID string) {
	if s.opts.Index == nil {
		return
	}
	entry, err := s.opts.Index.Get(ctx, sessionID)
	if err != nil {
		return
	}
	now := s.opts.Now().UTC()
	entry.LastActiveAt = now
	entry.UpdatedAt = now
	if err := s.opts.Index.Put(ctx, entry); err != nil {
		s.logf("活动时间写入失败（session=%s）：%v", sessionID, err)
	}
}

// ---- 淘汰与唤醒 -----------------------------------------------------------

// limits 归一化后的 LRU 参数（出厂 4 / 15）。
func (s *Server) limits() apphub.LRULimits { return s.opts.Limits.Normalized() }

// liveSessionIDs 返回当前**挂着活宿主**的会话（路由表非空）。
func (s *Server) liveSessionIDs() []string {
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	ids := make([]string, 0, len(s.hosts))
	for sessionID, entries := range s.hosts {
		if len(entries) > 0 {
			ids = append(ids, sessionID)
		}
	}
	sort.Strings(ids)
	return ids
}

// candidates 把"活宿主 + 索引行 + 记账"折成判定输入。
func (s *Server) candidates(ctx context.Context) []apphub.LRUCandidate {
	ids := s.liveSessionIDs()
	out := make([]apphub.LRUCandidate, 0, len(ids))
	for _, sessionID := range ids {
		entry, err := s.opts.Index.Get(ctx, sessionID)
		if err != nil {
			// 索引缺行（派生数据还没写上）：按"从未活动"处理（最旧），
			// 这样它反而是最该退场的那一个——不会因为索引坏了就永远占位。
			entry = contracthub.SessionEntry{SessionID: sessionID}
		}
		out = append(out, apphub.LRUCandidate{
			SessionID: sessionID, LastActiveAt: entry.LastActiveAt,
			Busy: s.busyReasonsOf(sessionID, entry),
		})
	}
	return out
}

// sweep 是"该淘汰谁"的执行入口：先判定、再逐个淘汰。
//
// 触发点是**决策点**（收到驱动请求 / 宿主注册），不是一个睡眠轮询：
// 空闲判定完全由 LastActiveAt 与注入时钟算出，不需要"每隔 N 秒醒来看一眼"。
// 同一时刻只允许一次 sweep（否则两个请求会同时选中同一个受害者）。
func (s *Server) sweep(ctx context.Context) {
	if !s.evictMu.TryLock() {
		return
	}
	defer s.evictMu.Unlock()
	decisions := apphub.SelectEvictions(s.candidates(ctx), s.opts.Now().UTC(), s.limits())
	for _, decision := range decisions {
		if err := s.evictLocked(ctx, decision.SessionID, decision.Cause); err != nil {
			// 淘汰失败不改判据：留一行日志，下次决策点再来。
			s.logf("淘汰未完成：session=%s cause=%s err=%v", decision.SessionID, decision.Cause, err)
		}
	}
}

// evict 显式淘汰（session.evict）。busy 时返回 *SessionBusyError。
func (s *Server) evict(ctx context.Context, sessionID string, cause apphub.EvictionCause) error {
	s.evictMu.Lock()
	defer s.evictMu.Unlock()
	return s.evictLocked(ctx, sessionID, cause)
}

func (s *Server) evictLocked(ctx context.Context, sessionID string, cause apphub.EvictionCause) error {
	entry, err := s.opts.Index.Get(ctx, sessionID)
	if err != nil {
		return apphub.ErrSessionNotFound
	}
	if reasons := s.busyReasonsOf(sessionID, entry); len(reasons) > 0 {
		return &SessionBusyError{SessionID: sessionID, Reasons: reasons}
	}
	upid, _, bound := s.hostBindingOf(sessionID)
	now := s.opts.Now().UTC()
	idleFor := now.Sub(entry.LastActiveAt)
	if !bound {
		// 没有活宿主：只把索引行收敛成 dormant（不产生淘汰记录——
		// 没有进程被杀，报"淘汰"会让运维去查一个不存在的现场）。
		s.markDormant(ctx, sessionID)
		return nil
	}
	drained := false
	// 1) drain：不再接新活 + 把尾刷盘（"先落盘再退"的唯一合法路径）。
	if err := s.DrainHost(sessionID, s.opts.DrainTimeout.Milliseconds()); err == nil {
		// 2) 等 host.deregister 让这条会话从路由表消失（drained 在它之前到达）。
		drained = s.waitUnbind(ctx, sessionID, s.opts.DrainTimeout+2*time.Second)
	}
	if !drained {
		// 3) 最后手段：kill（立即死、不 drained）。租约留给 TTL，绝不等它"应该写完了"。
		_ = s.KillHost(sessionID, "淘汰超时或 drain 失败")
		s.waitUnbind(ctx, sessionID, 2*time.Second)
	}
	// 4) 主动交还写权（保留 epoch，下一次授予 +1）。持有者已经 deregister 时
	//    这里会得到"没有持有者"，那是正常结局，不是错误。
	if arbiter, refused := s.leaseArbiter(); refused == nil && arbiter != nil {
		if releaseErr := arbiter.Release(ctx, upid); releaseErr != nil {
			s.logf("淘汰释放写权：session=%s epoch=%d 未释放（可能已由宿主交还）：%v",
				sessionID, upid.Epoch, releaseErr)
		}
	}
	// 5) 索引收敛 + 清空易失记账。
	s.markDormant(ctx, sessionID)
	record := EvictionRecord{
		SessionID: sessionID, Cause: cause, Epoch: upid.Epoch,
		LastActiveAt: entry.LastActiveAt, At: now, Drained: drained, IdleFor: idleFor,
	}
	for _, drainedRecord := range s.DrainedRecords() {
		if drainedRecord.UPID.Equal(upid) {
			record.AckedSeq = drainedRecord.AckedSeq
		}
	}
	s.evictions = append(s.evictions, record)
	s.logf("淘汰：session=%s cause=%s epoch=%d drained=%v idle=%s",
		sessionID, cause, upid.Epoch, drained, idleFor.Round(time.Second))
	s.publishBoardEvent(contracthub.MethodBoardEvent, sessionID, map[string]any{
		"kind": "evicted", "session_id": sessionID, "cause": cause,
		"epoch": upid.Epoch, "drained": drained,
	})
	return nil
}

// markDormant 把索引行置为 dormant（保留 LastActiveAt 与 last_seq：前者是历史事实，
// 后者是唤醒后时间线续写的起点）。
func (s *Server) markDormant(ctx context.Context, sessionID string) {
	entry, err := s.opts.Index.Get(ctx, sessionID)
	if err != nil {
		return
	}
	entry.State = contracthub.SessionStateDormant
	entry.UPID = contracthub.UPID{}
	entry.SubsessionCount = 0
	// 子进程身份也一起清：count=0 而 subsessions 还列着一串，读面会给出
	// "这个就没在跑的会话有不存在的子进程"这种自相矛盾的投影。
	entry.Subsessions = nil
	entry.BusyReasons = nil
	entry.UpdatedAt = s.opts.Now().UTC()
	if err := s.opts.Index.Put(ctx, entry); err != nil {
		s.logf("索引用 dormant 收敛失败（session=%s）：%v", sessionID, err)
	}
	s.clearBusy(sessionID)
}

// waitUnbind 等"这条会话真的没有活宿主了"。
//
// 这是**等一个进程把收尾流程走完**，不是空闲判定：判定的输入从头到尾只有
// LastActiveAt，这里等的是 drain/kill 的结果。
func (s *Server) waitUnbind(ctx context.Context, sessionID string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if _, _, bound := s.hostBindingOf(sessionID); !bound {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// Wake 唤醒一个已淘汰（或从未起过）的会话：拉起新宿主 → 等它注册 → 返回新 UPID。
//
// 顺序是"先让宿主自己 host.register 拿租约（store 给 epoch+1），再谈投递"：
// 板子绝不自造 upid 或预发租约——那会让 epoch 与写权真相分家（D9）。
func (s *Server) Wake(ctx context.Context, sessionID, reason string) (contracthub.UPID, error) {
	if _, upid, ok := s.hostConn(sessionID); ok {
		return upid, nil
	}
	if s.opts.Launcher == nil {
		return contracthub.UPID{}, ErrNoLauncher
	}
	entry, err := s.opts.Index.Get(ctx, sessionID)
	if err != nil {
		return contracthub.UPID{}, apphub.ErrSessionNotFound
	}
	// 状态先抬到 starting：驱动在 UI 上能立刻看到"正在拉起来"，而不是一个
	// 一直 dormant 的会话突然冒出事件。
	entry.State = contracthub.SessionStateStarting
	entry.UpdatedAt = s.opts.Now().UTC()
	if putErr := s.opts.Index.Put(ctx, entry); putErr != nil {
		s.logf("唤醒前置状态写入失败（session=%s）：%v", sessionID, putErr)
	}
	if launchErr := s.opts.Launcher.Launch(ctx, apphub.LaunchRequest{SessionID: sessionID, Reason: reason}); launchErr != nil {
		s.markDormant(ctx, sessionID)
		return contracthub.UPID{}, fmt.Errorf("%w: %v", ErrNoLauncher, launchErr)
	}
	if !s.waitBind(ctx, sessionID, s.opts.WakeTimeout) {
		s.markDormant(ctx, sessionID)
		return contracthub.UPID{}, fmt.Errorf("%w（session=%s，等待 %s）", ErrWakeTimeout, sessionID, s.opts.WakeTimeout)
	}
	_, upid, _ := s.hostConn(sessionID)
	s.evictMu.Lock()
	s.wakes = append(s.wakes, WakeRecord{
		SessionID: sessionID, Reason: reason, Epoch: upid.Epoch, PID: upid.PID,
		At: s.opts.Now().UTC(),
	})
	s.evictMu.Unlock()
	s.publishBoardEvent(contracthub.MethodBoardEvent, sessionID, map[string]any{
		"kind": "resumed", "session_id": sessionID, "epoch": upid.Epoch, "reason": reason,
	})
	s.logf("唤醒：session=%s reason=%s epoch=%d pid=%d", sessionID, reason, upid.Epoch, upid.PID)
	return upid, nil
}

// waitBind 等宿主注册（进程启动 + 装配 + 注册，所以给的是秒级预算）。
func (s *Server) waitBind(ctx context.Context, sessionID string, timeout time.Duration) bool {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	deadline := time.Now().Add(timeout)
	for {
		if _, _, bound := s.hostBindingOf(sessionID); bound {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// boardStreamSessionID 是板级事件在扇出器里的**保留流**。
//
// 为什么要一个保留流：board_event 是板级事实（appeared/evicted/resumed），不属于
// 任何会话的时间线。扇出器按会话保序，所以给它一条独立的流，才能保证
// "某会话的推送 seq == 盘上事件条数"（判据 5 对账的就是这一条）。若把板级事件
// 混进会话流，盘上 5 条而推送 seq=6，账就永远对不上。
const boardStreamSessionID = "@board"

// publishBoardEvent 推一条板级事件（没有扇出器或编码失败只记日志：
// 板级变化是观察面，不能因为推不出去就影响淘汰/唤醒本身）。
func (s *Server) publishBoardEvent(kind, sessionID string, payload map[string]any) {
	if s.opts.Push == nil {
		return
	}
	_ = sessionID // 语义上板级事件不属于任何会话；会话坐标在 payload 里
	raw, err := json.Marshal(payload)
	if err != nil {
		s.logf("板级事件编码失败：%v", err)
		return
	}
	if _, err := s.opts.Push.Publish(context.Background(), apphub.Event{
		// 板级事件走保留流：会话流的 seq 只数会话自己的事件（判据 5 的对账口径）。
		SessionID: boardStreamSessionID, Kind: kind, At: s.opts.Now().UTC(), Payload: raw,
	}); err != nil {
		s.logf("板级事件推送失败：%v", err)
	}
}

// enrich 把计算出来的 Busy / Pin 理由并进要返回给驱动的索引行。//
// 只在返回值上并（不改索引行）：Busy 的绝大部分来源是**进程内事实**
// （正在跑的回合、宿主声明的后台作业），把它写进索引反而会让"重启后索引里
// 还写着 turn_active"这种谎话有机会存在。
func (s *Server) enrich(entries []contracthub.SessionEntry) []contracthub.SessionEntry {
	out := make([]contracthub.SessionEntry, len(entries))
	for index, entry := range entries {
		entry = entry.Clone()
		entry.BusyReasons = s.busyReasonsOf(entry.SessionID, entry)
		out[index] = entry
	}
	return out
}

// evictableCount 数"现在可以被淘汰的活宿主"（board.state 的读数）。
//
// 口径与 SelectEvictions 完全一致（busy 一律不算），只是不真的淘汰。
func (s *Server) evictableCount(entries []contracthub.SessionEntry) int {
	limits := s.limits()
	now := s.opts.Now().UTC()
	count := 0
	for _, entry := range entries {
		if _, _, bound := s.hostBindingOf(entry.SessionID); !bound {
			continue
		}
		candidate := apphub.LRUCandidate{
			SessionID: entry.SessionID, LastActiveAt: entry.LastActiveAt,
			Busy: s.busyReasonsOf(entry.SessionID, entry),
		}
		if ok, _ := apphub.Evictable(candidate, now, limits); ok {
			count++
		}
	}
	return count
}

// LiveSessionIDs 返回当前挂着活宿主的会话（派生观察面：判据与运维读它，
// 不是写权真相——写权一律问 store）。
func (s *Server) LiveSessionIDs() []string { return s.liveSessionIDs() }

// HostBindingOf 读某会话当前的宿主绑定（判据与运维读面）。
func (s *Server) HostBindingOf(sessionID string) (contracthub.UPID, bool) {
	upid, _, ok := s.hostBindingOf(sessionID)
	return upid, ok
}

// Limits 返回归一化后的 LRU 参数（判据与运维读面）。
func (s *Server) Limits() apphub.LRULimits { return s.limits() }
