package hub

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// 索引项校验判据（Go 侧 sentinel，不属于线上 13 个协议错误码）。
var (
	ErrMissingObserverID      = errors.New("hub: missing observer_id")
	ErrMissingDriverID        = errors.New("hub: missing driver_id")
	ErrMissingObserverKind    = errors.New("hub: missing observer kind")
	ErrInvalidQueueCap        = errors.New("hub: observer queue_cap must be positive")
	ErrUnknownSessionState    = errors.New("hub: unknown session state")
	ErrUnknownBusyReason      = errors.New("hub: unknown busy/pin reason")
	ErrUnknownHostPhase       = errors.New("hub: unknown host phase")
	ErrInvalidSubsessionCount = errors.New("hub: subsession_count must not be negative")
)

// SessionState 是会话宿主的状态机取值（docs/arch/session-process-split.md §2.2）。
//
//	Dormant → Starting → Active ⇄ Idle → Stopping → Dormant
//	Starting/Active 失败 → Crashed（非终态，接管即 epoch+1）
//
// 状态只影响调度，不影响写权；写权只由 Lease 决定。
type SessionState string

// 会话状态取值。与设计文档逐字一致。
const (
	SessionStateDormant  SessionState = "dormant"
	SessionStateStarting SessionState = "starting"
	SessionStateActive   SessionState = "active"
	SessionStateIdle     SessionState = "idle"
	SessionStateCrashed  SessionState = "crashed"
	SessionStateStopping SessionState = "stopping"
)

// SessionStates 返回全部合法状态（按状态机顺序）。
func SessionStates() []SessionState {
	return []SessionState{
		SessionStateDormant,
		SessionStateStarting,
		SessionStateActive,
		SessionStateIdle,
		SessionStateCrashed,
		SessionStateStopping,
	}
}

// IsKnown 判断状态是否是契约内的取值（未知状态必须显式拒绝，不得当"空闲"）。
func (s SessionState) IsKnown() bool {
	for _, known := range SessionStates() {
		if s == known {
			return true
		}
	}
	return false
}

// BusyReason 是"不可淘汰"的理由（决策 D14 / 设计 §3.1 的 PinReason 词表）。
//
// 任一存在即不可被 LRU 淘汰：淘汰会杀掉正在跑的活，或让决策点消失。
type BusyReason string

// 五条 busy 理由，与决策 D14 逐字一致。
const (
	BusyReasonTurnActive       BusyReason = "turn_active"
	BusyReasonBackgroundJobs   BusyReason = "background_jobs"
	BusyReasonAwaitingApproval BusyReason = "awaiting_approval"
	BusyReasonSubsessionAlive  BusyReason = "subsession_alive"
	BusyReasonUserPinned       BusyReason = "user_pinned"
)

// BusyReasons 返回全部五条 busy 理由（按决策 D14 顺序）。
//
// 注意 user_pinned 同时是 busy 理由与 pin 来源：语义上"用户钉住"即不可淘汰。
func BusyReasons() []BusyReason {
	return []BusyReason{
		BusyReasonTurnActive,
		BusyReasonBackgroundJobs,
		BusyReasonAwaitingApproval,
		BusyReasonSubsessionAlive,
		BusyReasonUserPinned,
	}
}

// IsKnown 判断理由是否是契约词表内的取值。
func (b BusyReason) IsKnown() bool {
	for _, known := range BusyReasons() {
		if b == known {
			return true
		}
	}
	return false
}

// PinReason 是"会话被固定（pin）"的来源。当前与 busy 词表同源：
// 审批挂起（awaiting_approval）与用户手钉（user_pinned）也会 pin 住会话。
type PinReason = BusyReason

// PinReason 词表别名常量。
const (
	PinReasonAwaitingApproval = BusyReasonAwaitingApproval
	PinReasonUserPinned       = BusyReasonUserPinned
)

// ObservationFilter 是观察者的订阅范围：给定 session_ids 或 project_root，
// 两者都为空表示"全部会话"。空 session_ids 与 nil 语义相同。
type ObservationFilter struct {
	SessionIDs  []string `json:"session_ids,omitempty"`
	ProjectRoot string   `json:"project_root,omitempty"`
}

// Matches 判断某会话是否落在订阅范围内（纯谓词，不做排序/缓存）。
func (f ObservationFilter) Matches(sessionID, projectRoot string) bool {
	if f.ProjectRoot != "" && f.ProjectRoot != projectRoot {
		return false
	}
	if len(f.SessionIDs) == 0 {
		return true
	}
	for _, candidate := range f.SessionIDs {
		if candidate == sessionID {
			return true
		}
	}
	return false
}

// Observation 是一条观察者注册（决策 D15：观察者模式，禁止轮询）。
//
// 字段语义：
//   - Kind：驱动种类（gui/tui/bot/dot/debug），决定它能收哪些帧；
//   - Kinds：订阅的推送种类（event/session_state/board_event/...），空表示全部；
//   - QueueCap：有界队列容量，队满丢最新并推 gap；
//   - Cursors：每会话已确认的 seq（至少一次 + 客户端按 (session_id,seq) 去重）；
//   - FromCursor：重连时的补播起点（replay → synced）。
type Observation struct {
	ObserverID string            `json:"observer_id"`
	DriverID   string            `json:"driver_id"`
	Kind       string            `json:"kind"`
	Kinds      []string          `json:"kinds,omitempty"`
	Filter     ObservationFilter `json:"filter"`
	QueueCap   int               `json:"queue_cap"`
	Cursors    map[string]uint64 `json:"cursors,omitempty"`
	FromCursor uint64            `json:"from_cursor,omitempty"`
}

// Validate 校验注册形状：id/driver/kind 必填，QueueCap 必须为正（0 会被读成"无界"）。
func (o Observation) Validate() error {
	if strings.TrimSpace(o.ObserverID) == "" {
		return fmt.Errorf("hub: observation: %w", ErrMissingObserverID)
	}
	if strings.TrimSpace(o.DriverID) == "" {
		return fmt.Errorf("hub: observation: %w", ErrMissingDriverID)
	}
	if strings.TrimSpace(o.Kind) == "" {
		return fmt.Errorf("hub: observation: %w", ErrMissingObserverKind)
	}
	if o.QueueCap <= 0 {
		return fmt.Errorf("hub: observation queue_cap=%d: %w", o.QueueCap, ErrInvalidQueueCap)
	}
	return nil
}

// Subscribes 判断观察者是否订阅了某种推送。
func (o Observation) Subscribes(kind string) bool {
	if len(o.Kinds) == 0 {
		return true
	}
	for _, candidate := range o.Kinds {
		if candidate == kind {
			return true
		}
	}
	return false
}

// Clone 深拷贝观察者（切片与游标表），避免实现方与调用方共享可变状态。
func (o Observation) Clone() Observation {
	clone := o
	clone.Kinds = append([]string(nil), o.Kinds...)
	clone.Filter = ObservationFilter{
		SessionIDs:  append([]string(nil), o.Filter.SessionIDs...),
		ProjectRoot: o.Filter.ProjectRoot,
	}
	if o.Cursors != nil {
		clone.Cursors = make(map[string]uint64, len(o.Cursors))
		for sessionID, seq := range o.Cursors {
			clone.Cursors[sessionID] = seq
		}
	}
	return clone
}

// 承载阶段（`host.heartbeat` 的 phase 格，**不新增方法名**）。
//
// 为什么要有它：`board.state` 必须能回答"这个会话现在到底在干什么"——一个
// 只报"我活着"的宿主，和"我正忙 / 我正在收尾 / 我已经收完"的宿主，对
// "现在能不能安全退出"是两个完全不同的答案。四个取值刻意只覆盖收尾链路：
// idle/busy 是稳态，draining/drained 是级联过程中的两帧。
const (
	HostPhaseIdle     = "idle"
	HostPhaseBusy     = "busy"
	HostPhaseDraining = "draining"
	HostPhaseDrained  = "drained"
)

// HostPhases 返回全部合法阶段（顺序 = 生命周期顺序）。
func HostPhases() []string {
	return []string{HostPhaseIdle, HostPhaseBusy, HostPhaseDraining, HostPhaseDrained}
}

// IsKnownHostPhase 判断阶段是否在词表内。空串**不合法**：心跳要么报一个真实
// 阶段，要么不报这一格（缺格 = 未知，与"报了 idle"不是同一句话）。
func IsKnownHostPhase(phase string) bool {
	for _, known := range HostPhases() {
		if phase == known {
			return true
		}
	}
	return false
}

// HostEntry 是 `board.state` 的 `hosts[]` 一行：**哪个会话由哪个 pid 承载、什么阶段**。
//
// 来源只有两处事实：宿主 `host.register` 交出的 lease（session/epoch/pid/started_at）
// 与 `host.heartbeat` 的 phase 格。它不是第二份真相——写权仍只由 store 的 epoch 判，
// 这里只是那份事实的**可读投影**（判据 R2/R5 的观察面）。
//
// 全部字段 omitempty：P0 的回滚承诺是"老读侧零影响"，新读侧看到缺格就当作未知。
type HostEntry struct {
	SessionID  string    `json:"session_id"`
	PID        int       `json:"pid,omitempty"`
	Role       string    `json:"role,omitempty"`
	Phase      string    `json:"phase,omitempty"`
	StartedAt  time.Time `json:"started_at,omitempty"`
	LeaseEpoch uint64    `json:"lease_epoch,omitempty"`
}

// FrontendEntry 是 `board.state` 的 `frontends[]` 一行：**哪些前端在线、各自 ack 到哪个 seq**。
//
// 前端不在 liveness 面里（它可随时生灭），但"现在有几个窗口连着、它们各自看到哪"
// 是排查"人看不到东西"的第一句话。Cursors 是 observer.ack 的投影：缺某个会话的键
// = 那个前端还没确认过它的任何一条推送。
type FrontendEntry struct {
	ObserverID string            `json:"observer_id"`
	DriverID   string            `json:"driver_id,omitempty"`
	Kind       string            `json:"kind,omitempty"`
	PID        int               `json:"pid,omitempty"`
	BuildID    string            `json:"build_id,omitempty"`
	AttachedAt time.Time         `json:"attached_at,omitempty"`
	SessionIDs []string          `json:"session_ids,omitempty"`
	Cursors    map[string]uint64 `json:"cursors,omitempty"`
}

// SessionEntry 是控制板索引里的一行（索引是**派生**数据：与 store 不一致时以
// store 为准并自愈，因此这里只放可从 store 重建的字段）。
//
// LastSeq 是**已落盘**的最后一条事件序号（store 事件库里的 seq，不是推送 seq）。
// 它必须进索引：hub 冷启动后从盘上把它读回来当推送 seq 的起点，否则推送 seq
// 会从头重复，观察者按 (session_id,seq) 去重会把新事件当旧的丢掉（P2 实测）。
//
// Subsessions 是本会话名下子进程的**摘要投影**（docs/2026-11-09-subsession-dataflow
// §6.3）：来源 = 子进程 host.register 的 parent_upid + host.subsession.spawned；
// 进度由 host.subsession.progress 的推送更新它，**不进** host.append 事件库。
// 它同样满足"索引只放可重建的字段"：空 = 老数据 / 该会话没有子进程，都合法。
//
// Status / ApprovalCount / Unread / FailureKind 是 `session.list` / `board.state` 的
// **读时投影**（2026-12-10 状态事实 owner 收口）：Hub 在返回索引行时从驻留事实与
// 状态账本叠上来，**不写回索引**。四格全部可选：缺字段 = 老 hub / 未上报（前端退化为
// 灰点），绝不是"空闲/无未读"的断言。
type SessionEntry struct {
	SessionID       string              `json:"session_id"`
	UPID            UPID                `json:"upid"`
	State           SessionState        `json:"state"`
	Title           string              `json:"title"`
	UpdatedAt       time.Time           `json:"updated_at"`
	LastActiveAt    time.Time           `json:"last_active_at"`
	LastSeq         uint64              `json:"last_seq"`
	BusyReasons     []BusyReason        `json:"busy_reasons,omitempty"`
	PinReasons      []PinReason         `json:"pin_reasons,omitempty"`
	SubsessionCount int                 `json:"subsession_count"`
	Subsessions     []SubsessionSummary `json:"subsessions,omitempty"`
	IsSubsession    bool                `json:"is_subsession,omitempty"`
	// ParentSessionID 是**所属对象**（父会话的 session id，v33 新增，可选）。
	//
	// 它是从属关系的唯一持久事实：`session.create` 带 parent_session_id 时写进来，
	// Dot 派工建的 Worker 也写它（= Dot master 会话）。空 = 顶层会话 / 老数据，
	// 与「没有父」同义；从属判据（祖先链 / 配额）由 application/hub 的
	// Ancestors / IsDescendant / ChildrenCount 一处实现，这里只存事实。
	ParentSessionID string `json:"parent_session_id,omitempty"`
	// Status 是会话的**可见状态**（dto.SessionStatus 词表）：审批 > 运行 > 空闲。
	// 它由 hub 从驻留事实派生，不是宿主进程状态机（State）的翻译。
	Status dto.SessionStatus `json:"status,omitempty"`
	// ApprovalCount 是本会话当前待批审批数（驻留事实的计数投影）。
	ApprovalCount int `json:"approval_count,omitempty"`
	// Unread 是账本里"跑完但未读"的持久事实（跨 hub 重启存活）。
	Unread bool `json:"unread,omitempty"`
	// FailureKind 是账本里"上一轮模型原因失败"的分类；空 = 没有。
	FailureKind string `json:"failure_kind,omitempty"`
}

// Validate 校验索引行的形状：会话 ID 必须与 UPID 同源，状态必须在词表内，
// busy/pin 理由不得出现词表外的取值（否则淘汰判定会静默放行）。
func (e SessionEntry) Validate() error {
	if strings.TrimSpace(e.SessionID) == "" {
		return fmt.Errorf("hub: session entry: %w", ErrMissingSessionID)
	}
	if !e.UPID.IsZero() {
		if err := e.UPID.Validate(); err != nil {
			return fmt.Errorf("hub: session entry: %w", err)
		}
		if e.UPID.SessionID != e.SessionID {
			return fmt.Errorf("hub: session entry session=%q upid.session_id=%q: %w",
				e.SessionID, e.UPID.SessionID, ErrLeaseSessionMismatch)
		}
	}
	if !e.State.IsKnown() {
		return fmt.Errorf("hub: session entry state=%q: %w", e.State, ErrUnknownSessionState)
	}
	for _, reason := range e.BusyReasons {
		if !reason.IsKnown() {
			return fmt.Errorf("hub: session entry busy reason=%q: %w", reason, ErrUnknownBusyReason)
		}
	}
	for _, reason := range e.PinReasons {
		if !reason.IsKnown() {
			return fmt.Errorf("hub: session entry pin reason=%q: %w", reason, ErrUnknownBusyReason)
		}
	}
	if e.SubsessionCount < 0 {
		return fmt.Errorf("hub: session entry subsession_count=%d: %w",
			e.SubsessionCount, ErrInvalidSubsessionCount)
	}
	// Subsessions 是**可选**投影：空（nil 或零长）= 老数据 / 没有子进程，一律合法，
	// 不得因为它新增任何"老数据突然不合法"的态。非空时只校验"每条自身是不是一行
	// 能用的摘要"（缺 sub_id 的行无法去重、无法按 id 移除）。
	for index, summary := range e.Subsessions {
		if err := summary.Validate(); err != nil {
			return fmt.Errorf("hub: session entry subsessions[%d]: %w", index, err)
		}
	}
	return nil
}

// Busy 判断索引行当前是否不可淘汰（任一 busy 理由或任一 pin 理由）。
func (e SessionEntry) Busy() bool {
	return len(e.BusyReasons) > 0 || len(e.PinReasons) > 0
}

// Clone 深拷贝索引行（切片），供实现方在锁外返回。
//
// `SubsessionSummary.UpdatedAt` 是**指针**（nil = 没上报，不落键），所以"深拷贝"这一条
// 对它也成立：逐条把所指的那一格复制成新值，不让 clone 与原行共用同一个 `*time.Time`
// ——否则拿到 clone 的一方（`application/hub/server` 的读改写）一旦就地改时刻，
// 索引里那份也会跟着变，"锁外返回的副本"就不再是副本。
func (e SessionEntry) Clone() SessionEntry {
	clone := e
	clone.BusyReasons = append([]BusyReason(nil), e.BusyReasons...)
	clone.PinReasons = append([]PinReason(nil), e.PinReasons...)
	clone.Subsessions = nil
	if len(e.Subsessions) > 0 {
		clone.Subsessions = make([]SubsessionSummary, len(e.Subsessions))
		for index, summary := range e.Subsessions {
			if summary.UpdatedAt != nil {
				at := *summary.UpdatedAt
				summary.UpdatedAt = &at
			}
			clone.Subsessions[index] = summary
		}
	}
	return clone
}
