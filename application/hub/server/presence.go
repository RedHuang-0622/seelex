package server

// presence.go —— **承载可观测**（P0，不改行为）：`board.state` 的 `hosts[]` /
// `frontends[]` 两张登记表。
//
// 这个文件解决的问题只是一句话：**"哪个会话由哪个 pid 承载、什么阶段、哪些前端
// 在线且各自 ack 到哪个 seq"必须能从一个只读回执里读出来**（判据 R2/R5 的观察面）。
//
// 三条纪律（判据直接测它们）：
//  1. **不是第二份真相**：hosts 的来源只有宿主 `host.register` 交出的 lease 与
//     `host.heartbeat` 的 phase 格；写权判定仍然只问 store 的 epoch（D9）。
//     这里存的是那份事实的可读投影，读面失败不影响任何授权结论。
//  2. **只加不删**：`board.state` 新增的两块全 `omitempty`，老读侧看到的就是
//     原来那份回执（P0 的回滚承诺）。
//  3. **不新增方法名**：phase 挂在既有 `host.heartbeat` 载荷里，pid/build_id 挂在
//     既有 `observer.register` 里，cursors 挂在既有 `observer.ack` 里——升版是 P2
//     的事（`board.shutdown`），P0 一个方法名都不加。

import (
	"sort"
	"strings"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// hostPresence 是一条宿主登记（`board.state.hosts[]` 的进程内形态）。
type hostPresence struct {
	pid       int
	phase     string
	startedAt time.Time
	epoch     uint64
}

// noteHostBound 记录"这个会话现在由这个进程承载"（来源 = store 授予的那版 lease）。
//
// phase 沿用上一次的观测值（缺省 idle）：重注册只说明"换了一任宿主"，不说明
// 它此刻忙不忙；真实阶段由宿主自己的下一次心跳覆盖。
func (s *Server) noteHostBound(lease contracthub.Lease, now time.Time) {
	upid := lease.UPID.Normalize()
	if upid.SessionID == "" {
		return
	}
	s.presenceMu.Lock()
	defer s.presenceMu.Unlock()
	if s.hostPresence == nil {
		s.hostPresence = make(map[string]hostPresence)
	}
	phase := s.hostPresence[upid.SessionID].phase
	if !contracthub.IsKnownHostPhase(phase) {
		phase = contracthub.HostPhaseIdle
	}
	s.hostPresence[upid.SessionID] = hostPresence{
		pid:       upid.PID,
		phase:     phase,
		startedAt: upid.StartedAt,
		epoch:     upid.Epoch,
	}
}

// noteHostPhase 覆盖一次宿主自报的阶段（来源 = `host.heartbeat` 的 phase 格）。
//
// 未知阶段**不写**：心跳里的垃圾值不该把登记表变成一个"看起来有阶段"的谎话，
// 也不该影响已有的读数（读面保持上一次的真实观测）。
func (s *Server) noteHostPhase(sessionID, phase string, pid int) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || !contracthub.IsKnownHostPhase(phase) {
		return
	}
	s.presenceMu.Lock()
	defer s.presenceMu.Unlock()
	if s.hostPresence == nil {
		s.hostPresence = make(map[string]hostPresence)
	}
	entry := s.hostPresence[sessionID]
	entry.phase = phase
	if pid > 0 {
		entry.pid = pid
	}
	s.hostPresence[sessionID] = entry
}

// noteHostDrained 把阶段钉成 drained（来源 = `host.drained` 这条事实帧）。
//
// 为什么不靠心跳：drain 一开始宿主就停心跳了（`drainLocked` 先 close(hbStop)），
// 所以"已收完"这一帧只能由 host.drained 自己交代。
func (s *Server) noteHostDrained(upid contracthub.UPID) {
	upid = upid.Normalize()
	if upid.SessionID == "" {
		return
	}
	s.noteHostPhase(upid.SessionID, contracthub.HostPhaseDrained, upid.PID)
}

// forgetHost 摘掉一个会话的宿主登记（宿主 deregister / 路由被摘时调用）。
func (s *Server) forgetHost(sessionID string) {
	if sessionID == "" {
		return
	}
	s.presenceMu.Lock()
	delete(s.hostPresence, sessionID)
	s.presenceMu.Unlock()
}

// hostEntries 返回宿主登记的稳定快照（按 session_id 升序，读面可逐字比对）。
func (s *Server) hostEntries() []contracthub.HostEntry {
	s.presenceMu.Lock()
	entries := make([]contracthub.HostEntry, 0, len(s.hostPresence))
	for sessionID, presence := range s.hostPresence {
		entries = append(entries, contracthub.HostEntry{
			SessionID:  sessionID,
			PID:        presence.pid,
			Phase:      presence.phase,
			StartedAt:  presence.startedAt,
			LeaseEpoch: presence.epoch,
		})
	}
	s.presenceMu.Unlock()
	sort.Slice(entries, func(i, j int) bool { return entries[i].SessionID < entries[j].SessionID })
	return entries
}

// attachFrontend 登记一个前端实例（来源 = `observer.register` 的 pid/build_id 两格）。
//
// 前端**不在 liveness 面里**：它随时可以死，死掉只该表现为"这一行消失了"。
// 所以这张表只做读面，不参与任何"要不要退"的判定。
func (s *Server) attachFrontend(observation contracthub.Observation, pid int, buildID string, now time.Time) {
	observerID := strings.TrimSpace(observation.ObserverID)
	if observerID == "" {
		return
	}
	s.presenceMu.Lock()
	defer s.presenceMu.Unlock()
	if s.frontends == nil {
		s.frontends = make(map[string]contracthub.FrontendEntry)
	}
	entry := s.frontends[observerID]
	entry.ObserverID = observerID
	entry.DriverID = strings.TrimSpace(observation.DriverID)
	entry.Kind = strings.TrimSpace(observation.Kind)
	entry.PID = pid
	entry.BuildID = strings.TrimSpace(buildID)
	entry.AttachedAt = now.UTC()
	entry.SessionIDs = append([]string(nil), observation.Filter.SessionIDs...)
	s.frontends[observerID] = entry
}

// ackFrontend 把一次 ack 的**钳制后**游标落到登记表（来源 = `observer.ack` 回执）。
//
// 存的是 Fanout 钳制后的值而不是请求里的原值：驱动"我 ack 了 5"与板子"我接受了 3"
// 是两件事，读面必须回答后者。
func (s *Server) ackFrontend(observerID string, cursors map[string]uint64) {
	observerID = strings.TrimSpace(observerID)
	if observerID == "" || len(cursors) == 0 {
		return
	}
	s.presenceMu.Lock()
	defer s.presenceMu.Unlock()
	entry, ok := s.frontends[observerID]
	if !ok {
		return
	}
	if entry.Cursors == nil {
		entry.Cursors = make(map[string]uint64, len(cursors))
	}
	for sessionID, seq := range cursors {
		entry.Cursors[sessionID] = seq
	}
	s.frontends[observerID] = entry
}

// forgetFrontend 摘掉一个前端实例（注销 / 推送循环退场 / 连接断开）。
func (s *Server) forgetFrontend(observerID string) {
	observerID = strings.TrimSpace(observerID)
	if observerID == "" {
		return
	}
	s.presenceMu.Lock()
	delete(s.frontends, observerID)
	s.presenceMu.Unlock()
}

// frontendEntries 返回前端登记的稳定快照（按 observer_id 升序）。
//
// 游标表逐条复制：读面拿到的是副本，不是登记表里的那张 map（否则调用方一改，
// "谁 ack 到几"就跟着变了）。
func (s *Server) frontendEntries() []contracthub.FrontendEntry {
	s.presenceMu.Lock()
	entries := make([]contracthub.FrontendEntry, 0, len(s.frontends))
	for _, frontend := range s.frontends {
		clone := frontend
		clone.SessionIDs = append([]string(nil), frontend.SessionIDs...)
		if frontend.Cursors != nil {
			clone.Cursors = make(map[string]uint64, len(frontend.Cursors))
			for sessionID, seq := range frontend.Cursors {
				clone.Cursors[sessionID] = seq
			}
		}
		entries = append(entries, clone)
	}
	s.presenceMu.Unlock()
	sort.Slice(entries, func(i, j int) bool { return entries[i].ObserverID < entries[j].ObserverID })
	return entries
}

// Frontends 是前端登记的只读快照（运维读面 / 判据用）。
func (s *Server) Frontends() []contracthub.FrontendEntry { return s.frontendEntries() }

// Hosts 是宿主登记的只读快照（运维读面 / 判据用）。
func (s *Server) Hosts() []contracthub.HostEntry { return s.hostEntries() }
