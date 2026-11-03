// presence.go —— **承载可观测**：`board.state` 的 `hosts[]` / `frontends[]` 两张登记表
// （从 `application/hub/server/presence.go` 整体搬到 boardunit，见 doc.go 的台账）。
//
// 这个文件解决的问题只是一句话：**"哪个会话由哪个 pid 承载、什么阶段、哪些前端
// 在线且各自 ack 到哪个 seq"必须能从一个只读回执里读出来**（判据 R2/R5 的观察面）。
//
// 三条纪律（判据直接测它们）：
//  1. **不是第二份真相**：hosts 的来源只有宿主 `host.register` 交出的 lease 与
//     `host.heartbeat` 的 phase 格；写权判定仍然只问 store 的 epoch（D9）。
//     这里存的是那份事实的可读投影，读面失败不影响任何授权结论。
//  2. **只加不删**：`board.state` 两块全 `omitempty`，老读侧看到的就是原来那份回执。
//  3. **不新增方法名**：phase 挂在既有 `host.heartbeat` 载荷里，pid/build_id 挂在
//     既有 `observer.register` 里，cursors 挂在既有 `observer.ack` 里。
//
// 搬迁口径：**行为逐字不变**。两张表原来共用 `server.Server.presenceMu` 一把锁，
// 这里继续共用一把（拆锁会动"读面是否同一时刻可见"的判据，那是另一件事）。
// 这里也不认识连接、帧、写超时与路由表——那正是它搬得出来的原因。
package boardunit

import (
	"sort"
	"strings"
	"sync"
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

// Presence 是一个板上**承载可观测**的持有者（宿主登记表 + 前端登记表）。
//
// 零值可用：两张表在首次写入时按需创建，读空表返回空切片而不是 nil 表。
// 它持有一把锁（mu），保护下面两格；这与搬走之前 `presenceMu` 的语义完全相同。
type Presence struct {
	mu        sync.Mutex
	hosts     map[string]hostPresence
	frontends map[string]contracthub.FrontendEntry
}

// NoteHostBound 记录"这个会话现在由这个进程承载"（来源 = store 授予的那版 lease）。
//
// phase 沿用上一次的观测值（缺省 idle）：重注册只说明"换了一任宿主"，不说明
// 它此刻忙不忙；真实阶段由宿主自己的下一次心跳覆盖。
func (p *Presence) NoteHostBound(lease contracthub.Lease, now time.Time) {
	upid := lease.UPID.Normalize()
	if upid.SessionID == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.hosts == nil {
		p.hosts = make(map[string]hostPresence)
	}
	phase := p.hosts[upid.SessionID].phase
	if !contracthub.IsKnownHostPhase(phase) {
		phase = contracthub.HostPhaseIdle
	}
	p.hosts[upid.SessionID] = hostPresence{
		pid:       upid.PID,
		phase:     phase,
		startedAt: upid.StartedAt,
		epoch:     upid.Epoch,
	}
}

// NoteHostPhase 覆盖一次宿主自报的阶段（来源 = `host.heartbeat` 的 phase 格）。
//
// 未知阶段**不写**：心跳里的垃圾值不该把登记表变成一个"看起来有阶段"的谎话，
// 也不该影响已有的读数（读面保持上一次的真实观测）。
func (p *Presence) NoteHostPhase(sessionID, phase string, pid int) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || !contracthub.IsKnownHostPhase(phase) {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.hosts == nil {
		p.hosts = make(map[string]hostPresence)
	}
	entry := p.hosts[sessionID]
	entry.phase = phase
	if pid > 0 {
		entry.pid = pid
	}
	p.hosts[sessionID] = entry
}

// NoteHostDrained 把阶段钉成 drained（来源 = `host.drained` 这条事实帧）。
//
// 为什么不靠心跳：drain 一开始宿主就停心跳了（`drainLocked` 先 close(hbStop)），
// 所以"已收完"这一帧只能由 host.drained 自己交代。
func (p *Presence) NoteHostDrained(upid contracthub.UPID) {
	upid = upid.Normalize()
	if upid.SessionID == "" {
		return
	}
	p.NoteHostPhase(upid.SessionID, contracthub.HostPhaseDrained, upid.PID)
}

// ForgetHost 摘掉一个会话的宿主登记（宿主 deregister / 路由被摘时调用）。
func (p *Presence) ForgetHost(sessionID string) {
	if sessionID == "" {
		return
	}
	p.mu.Lock()
	delete(p.hosts, sessionID)
	p.mu.Unlock()
}

// HostEntries 返回宿主登记的稳定快照（按 session_id 升序，读面可逐字比对）。
func (p *Presence) HostEntries() []contracthub.HostEntry {
	p.mu.Lock()
	entries := make([]contracthub.HostEntry, 0, len(p.hosts))
	for sessionID, presence := range p.hosts {
		entries = append(entries, contracthub.HostEntry{
			SessionID:  sessionID,
			PID:        presence.pid,
			Phase:      presence.phase,
			StartedAt:  presence.startedAt,
			LeaseEpoch: presence.epoch,
		})
	}
	p.mu.Unlock()
	sort.Slice(entries, func(i, j int) bool { return entries[i].SessionID < entries[j].SessionID })
	return entries
}

// AttachFrontend 登记一个前端实例（来源 = `observer.register` 的 pid/build_id 两格）。
//
// 前端**不在 liveness 面里**：它随时可以死，死掉只该表现为"这一行消失了"。
// 所以这张表只做读面，不参与任何"要不要退"的判定。
func (p *Presence) AttachFrontend(observation contracthub.Observation, pid int, buildID string, now time.Time) {
	observerID := strings.TrimSpace(observation.ObserverID)
	if observerID == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.frontends == nil {
		p.frontends = make(map[string]contracthub.FrontendEntry)
	}
	entry := p.frontends[observerID]
	entry.ObserverID = observerID
	entry.DriverID = strings.TrimSpace(observation.DriverID)
	entry.Kind = strings.TrimSpace(observation.Kind)
	entry.PID = pid
	entry.BuildID = strings.TrimSpace(buildID)
	entry.AttachedAt = now.UTC()
	entry.SessionIDs = append([]string(nil), observation.Filter.SessionIDs...)
	p.frontends[observerID] = entry
}

// AckFrontend 把一次 ack 的**钳制后**游标落到登记表（来源 = `observer.ack` 回执）。
//
// 存的是 Fanout 钳制后的值而不是请求里的原值：驱动"我 ack 了 5"与板子"我接受了 3"
// 是两件事，读面必须回答后者。
func (p *Presence) AckFrontend(observerID string, cursors map[string]uint64) {
	observerID = strings.TrimSpace(observerID)
	if observerID == "" || len(cursors) == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.frontends[observerID]
	if !ok {
		return
	}
	if entry.Cursors == nil {
		entry.Cursors = make(map[string]uint64, len(cursors))
	}
	for sessionID, seq := range cursors {
		entry.Cursors[sessionID] = seq
	}
	p.frontends[observerID] = entry
}

// ForgetFrontend 摘掉一个前端实例（注销 / 推送循环退场 / 连接断开）。
func (p *Presence) ForgetFrontend(observerID string) {
	observerID = strings.TrimSpace(observerID)
	if observerID == "" {
		return
	}
	p.mu.Lock()
	delete(p.frontends, observerID)
	p.mu.Unlock()
}

// FrontendEntries 返回前端登记的稳定快照（按 observer_id 升序）。
//
// 游标表逐条复制：读面拿到的是副本，不是登记表里的那张 map（否则调用方一改，
// "谁 ack 到几"就跟着变了）。
func (p *Presence) FrontendEntries() []contracthub.FrontendEntry {
	p.mu.Lock()
	entries := make([]contracthub.FrontendEntry, 0, len(p.frontends))
	for _, frontend := range p.frontends {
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
	p.mu.Unlock()
	sort.Slice(entries, func(i, j int) bool { return entries[i].ObserverID < entries[j].ObserverID })
	return entries
}
