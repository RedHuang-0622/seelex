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
//  2. Busy 的会话完全在 LRU 范围外：五条理由任一存在即跳过，也不占空闲会话的
//     容量名额；宁可活宿主数超过 MaxLiveHosts，也不杀正在跑的活。
//  3. 淘汰必须先落盘再退：drain 让宿主把尾刷完并上报 drained{acked_seq}，
//     没等到就 kill（kill 之后租约交 TTL，绝不做"我猜它写完了"）。

// 本地失败判据（不进 13 个协议码）。
var (
	// ErrNoLauncher 表示本板不知道 sessiond 在哪：唤醒无从谈起。
	ErrNoLauncher = errors.New("hub/server: 未装配宿主启动器（HostLauncher 为空）")
	// ErrLaunchFailed 表示 HostLauncher 已装配并执行，但拉起或生成宿主规格失败。
	ErrLaunchFailed = errors.New("hub/server: 拉起宿主失败")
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

// ---- 驻留事实（busy 记账 / durable 身份 / 待批卡投影）-------------------------
//
// 这一整块（五条"不可淘汰"理由的记账、盘上重建出来的 durable 身份、待批卡的线上
// 投影、冷启动重建）已搬到 `application/hub/units/sessionunit`（W3 units 分包，
// board-migration-plan.md §2.2：`busy_restore.go` 与 `lru*.go` 的驻留部分是
// **sessionunit** 的领域）。
//
// 为什么搬得动：它们全是板侧状态 + 板侧判据，一处也不碰连接/帧/路由表。搬走之后
// 本文件只剩 LRU 的**执行面**（判定交给 application/hub.SelectEvictions，执行要靠
// DrainHost / KillHost / 路由表——那些是传输层与板侧路由，搬不动也不该搬）。
//
// 判据从哪读：`s.residency.Reasons(...)`（busy 词表顺序与保守方向）、
// `s.residency.DurableKeys(...)`（"在等的是哪一笔"）、`s.residency.Report()`
// （冷启动重建读数）。server 侧只为既有判据保留了 5 个**一条语句、零判据**的窄面，
// 见 residency_facade.go。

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

// capacitySessionIDs keeps execution-only hosts outside the user-session LRU
// capacity. Teammate and Work Item sessions still need their own sessiond, but
// their process count must not displace ordinary sessions from the user's
// resident-session budget.
func capacitySessionIDs(ids []string) []string {
	kept := make([]string, 0, len(ids))
	for _, sessionID := range ids {
		if !contracthub.IsDerivedSessionID(sessionID) {
			kept = append(kept, sessionID)
		}
	}
	return kept
}

// appendSubsessionAliveReason 按图索引合并 subsession_alive 理由（保持 D14 词表顺序并去重）。
// candidates()、evictLocked()、enrich()、evictableCount() 四处共用这唯一一份判据。
func (s *Server) appendSubsessionAliveReason(sessionID string, reasons []contracthub.BusyReason) []contracthub.BusyReason {
	if len(s.runningChildrenOf(sessionID)) == 0 {
		return reasons
	}
	for _, reason := range reasons {
		if reason == contracthub.BusyReasonSubsessionAlive {
			return reasons
		}
	}
	merged := make([]contracthub.BusyReason, 0, len(reasons)+1)
	for _, known := range contracthub.BusyReasons() {
		if known == contracthub.BusyReasonSubsessionAlive {
			merged = append(merged, known)
			continue
		}
		for _, reason := range reasons {
			if reason == known {
				merged = append(merged, reason)
				break
			}
		}
	}
	return merged
}

// candidates 把"活宿主 + 索引行 + 记账"折成判定输入。
//
// 名下有在跑下级的会话（pending）不进淘汰候选：它们的活是下级的，淘汰它们等于
// 用一个空闲判定杀掉正在被使用的会话（B4/D27）。这条事实来自图索引，不靠进程计数。
func (s *Server) candidates(ctx context.Context) []apphub.LRUCandidate {
	candidates := s.residency.LRUCandidates(ctx, capacitySessionIDs(s.liveSessionIDs()), s.attachedSessionIDs(ctx))
	for index := range candidates {
		candidates[index].Busy = s.appendSubsessionAliveReason(candidates[index].SessionID, candidates[index].Busy)
	}
	return candidates
}

// attachedSessionIDs 返回被前端显式 attach 的会话。空 filter 表示“观察全部”
// 级测试流，不把每个会话都误判成有人正在查看；只有 filter.session_ids 才是
// 前端对具体会话的 attach 事实。
func (s *Server) attachedSessionIDs(ctx context.Context) map[string]bool {
	if s.opts.Push == nil {
		return nil
	}
	observations, err := s.opts.Push.List(ctx)
	if err != nil {
		return nil
	}
	attached := make(map[string]bool)
	for _, observation := range observations {
		for _, sessionID := range observation.Filter.SessionIDs {
			if sessionID != "" {
				attached[sessionID] = true
			}
		}
	}
	return attached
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
			// 淘汰失败不改判据：留一行日志，下次决策点再来。pid 若可取
			// （宿主仍在路由表里）一并记，现场排查不用再对一遍路由表。
			pid := 0
			if upid, _, bound := s.hostBindingOf(decision.SessionID); bound {
				pid = upid.PID
			}
			s.logf("淘汰未完成：session=%s cause=%s pid=%d err=%v", decision.SessionID, decision.Cause, pid, err)
		}
	}
}

// requestSweep 在响应路径之外安排一次容量判定。回合结束事件已经把该会话刷新为
// 最近活动；若此前它因 busy 暂时让活宿主数超过上限，完成瞬间就是唯一应立刻收敛
// 的决策点。异步执行避免 drain 阻塞宿主 append 的回执。
func (s *Server) requestSweep() {
	ctx := s.sweepCtx
	if ctx == nil {
		ctx = context.Background()
	}
	go s.sweep(ctx)
}

// evict 显式淘汰（session.evict）。busy 时返回 *SessionBusyError。
func (s *Server) evict(ctx context.Context, sessionID string, cause apphub.EvictionCause) error {
	s.evictMu.Lock()
	defer s.evictMu.Unlock()
	return s.evictLocked(ctx, sessionID, cause)
}

func (s *Server) evictLocked(ctx context.Context, sessionID string, cause apphub.EvictionCause) error {
	entry, reasons, err := s.residency.EvictionState(ctx, sessionID)
	if err != nil {
		return apphub.ErrSessionNotFound
	}
	reasons = s.appendSubsessionAliveReason(sessionID, reasons)
	if len(reasons) > 0 {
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
		// kill 失败不再裸吞（v24，RC-2 观测面）：吞掉后"淘汰失败但进程还活着"只能靠
		// epoch 攀升倒推——把 session / epoch / reason 留在日志里，现场一查便知。
		const killReason = "淘汰超时或 drain 失败"
		if killErr := s.KillHost(sessionID, killReason); killErr != nil {
			s.logf("淘汰兜底 kill 未送达：session=%s epoch=%d reason=%s err=%v",
				sessionID, upid.Epoch, killReason, killErr)
		}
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
	s.residency.MarkDormant(ctx, sessionID)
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
	// 图遍历先于单点唤醒（B3）：上级不在线的先递归叫醒，再拉目标自己。没有图索引时
	// 退回单点唤醒，行为与接入图之前逐字一致。
	if s.opts.Graph != nil {
		if _, err := s.opts.Graph.Start(ctx, sessionID, apphub.StartHooks{
			IsOnline: func(id string) bool {
				_, _, ok := s.hostConn(id)
				return ok
			},
			Wake: func(ctx context.Context, id string) error {
				_, wakeErr := s.wakeOne(ctx, id, reason)
				return wakeErr
			},
		}); err != nil {
			return contracthub.UPID{}, err
		}
		if _, upid, ok := s.hostConn(sessionID); ok {
			return upid, nil
		}
		return contracthub.UPID{}, ErrWakeTimeout
	}
	return s.wakeOne(ctx, sessionID, reason)
}

// wakeOne 拉起并等待一个会话的宿主注册（不处理上级遍历：那是 Wake 的编排）。
func (s *Server) wakeOne(ctx context.Context, sessionID, reason string) (contracthub.UPID, error) {
	if _, upid, ok := s.hostConn(sessionID); ok {
		return upid, nil
	}
	// 索引先于"能不能拉起"：不存在的会话必须回 SESSION_NOT_FOUND。反过来的顺序
	// 会把"你写错了会话 ID"报成"宿主不可达"（没装启动器时尤甚），把人的排查
	// 引到错的方向上去——错误码是判据的一部分，不是措辞。
	entry, err := s.opts.Index.Get(ctx, sessionID)
	if err != nil {
		// 已绑定 Dot 的 master 会话可能缺派生索引行：Dot 从未落过转录时，冷启动的
		// sessions-json 扫描看不见它，但 Dot 注册表的 bound 绑定是权威事实。按绑定
		// 幂等补行后再唤醒（判据与补行实现唯一，见 healBoundDotMasterIndex）。
		if _, healErr := s.healBoundDotMasterIndex(ctx, sessionID); healErr != nil {
			s.logf("唤醒前补建 Dot master 索引失败（session=%s）：%v", sessionID, healErr)
		}
		entry, err = s.opts.Index.Get(ctx, sessionID)
		if err != nil {
			return contracthub.UPID{}, apphub.ErrSessionNotFound
		}
	}
	if s.opts.Launcher == nil {
		return contracthub.UPID{}, ErrNoLauncher
	}
	// 状态先抬到 starting：驱动在 UI 上能立刻看到"正在拉起来"，而不是一个
	// 一直 dormant 的会话突然冒出事件。
	entry.State = contracthub.SessionStateStarting
	entry.UpdatedAt = s.opts.Now().UTC()
	if putErr := s.opts.Index.Put(ctx, entry); putErr != nil {
		s.logf("唤醒前置状态写入失败（session=%s）：%v", sessionID, putErr)
	}
	workspaceID := ""
	if s.opts.WorkspaceBinder != nil {
		workspaceID, _ = s.opts.WorkspaceBinder.SessionWorkspace(ctx, sessionID)
	}
	request := apphub.LaunchRequest{
		SessionID:   sessionID,
		Reason:      reason,
		WorkspaceID: workspaceID,
	}
	if s.opts.DispatchBoard != nil {
		roleID, pluginID, ok, roleErr := s.opts.DispatchBoard.WorkerBindingOf(ctx, sessionID)
		if roleErr != nil {
			s.markDormant(ctx, sessionID)
			return contracthub.UPID{}, fmt.Errorf("%w（session=%s 的 Worker 角色/插件反查失败）: %w", ErrLaunchFailed, sessionID, roleErr)
		}
		if ok {
			request.WorkerRole = strings.TrimSpace(roleID)
			request.WorkerPlugin = strings.TrimSpace(pluginID)
		}
	}
	if entry.IsSubsession && s.opts.Graph != nil {
		parents := s.opts.Graph.ParentsOf(sessionID)
		if len(parents) == 0 {
			s.markDormant(ctx, sessionID)
			return contracthub.UPID{}, fmt.Errorf("%w（session=%s 是下级会话但档案里没有溯源）", ErrLaunchFailed, sessionID)
		}
		request.IsSubsession = true
		request.Parents = parents
		request.ChildLaunch = s.opts.Graph.LaunchOf(sessionID)
		// 主上级：取第一个在线的上级宿主（Wake 的 Start 已经把它们叫齐）。没有在线的
		// 上级就显式失败——下级会话的身份（SubID 与进度归属）挂在父 UPID 上。
		for _, parent := range parents {
			if _, upid, ok := s.hostConn(parent); ok {
				request.ParentUPID = upid.Key()
				break
			}
		}
		if request.ParentUPID == "" {
			s.markDormant(ctx, sessionID)
			return contracthub.UPID{}, fmt.Errorf("%w（session=%s 的上级都不在线）", ErrLaunchFailed, sessionID)
		}
	}
	if launchErr := s.opts.Launcher.Launch(ctx, request); launchErr != nil {
		s.markDormant(ctx, sessionID)
		return contracthub.UPID{}, fmt.Errorf("%w: %w", ErrLaunchFailed, launchErr)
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
		entry.BusyReasons = s.appendSubsessionAliveReason(entry.SessionID, s.residency.Reasons(entry.SessionID, entry))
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
	attached := s.attachedSessionIDs(context.Background())
	count := 0
	for _, entry := range entries {
		if _, _, bound := s.hostBindingOf(entry.SessionID); !bound {
			continue
		}
		candidate := apphub.LRUCandidate{
			SessionID: entry.SessionID, LastActiveAt: entry.LastActiveAt,
			Busy:     s.appendSubsessionAliveReason(entry.SessionID, s.residency.Reasons(entry.SessionID, entry)),
			Attached: attached[entry.SessionID],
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
