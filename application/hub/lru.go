package hub

import (
	"sort"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 LRU 淘汰策略（实施规格 §1 D13/D14 与 control-board-and-driver-api §5）。
//
// 这里只有**判定**，没有副作用：给定"哪些会话还挂着活宿主 + 它们各自最后一次
// 真实活动的时间 + 各自的不可淘汰理由"，回答"该淘汰谁、为什么"。执行淘汰
// （drain → drained → 释放写权 → 置 dormant）、唤醒与忙碌记账在
// application/hub/server/lru.go——策略与副作用分开，判定才能被单测钉死。
//
// 两条纪律（写死在类型里，而不是写在注释里）：
//  1. **Busy 的会话永远不会出现在结果里**。五条理由任一存在即跳过，宁可超出
//     MaxLiveHosts 也不杀正在跑的活（D14）。
//  2. **LastActiveAt 是唯一的时间输入**。本包不读时钟以外的任何"活跃"信号，
//     所以"谁往这个字段里写"就是唯一要审的地方：只有真实活动（回合开始、
//     事件追加）能写它，轮询（session.list / board.state）不许写。

// LRU 的出厂参数（D13）。与 kernel/limit 的 runtime.max_live_hosts /
// runtime.max_idle_minutes 是同一对数字：那里的配置值经装配传到这里。
const (
	DefaultMaxLiveHosts   = 4
	DefaultMaxIdleMinutes = 15
)

// LRULimits 是淘汰策略的两个数。零值 = 取出厂值（4 / 15），
// 负值按"未配置"处理——淘汰策略不接受"负数 = 无限制"这种读法：
// 那样一次笔误就会让内存随会话数无界增长。
type LRULimits struct {
	MaxLiveHosts   int `json:"max_live_hosts,omitempty"`
	MaxIdleMinutes int `json:"max_idle_minutes,omitempty"`
}

// Normalized 填出厂值并保证两个数都是正的。
func (l LRULimits) Normalized() LRULimits {
	if l.MaxLiveHosts <= 0 {
		l.MaxLiveHosts = DefaultMaxLiveHosts
	}
	if l.MaxIdleMinutes <= 0 {
		l.MaxIdleMinutes = DefaultMaxIdleMinutes
	}
	return l
}

// IdleWindow 是空闲多久算"可以因空闲被淘汰"。
func (l LRULimits) IdleWindow() time.Duration {
	return time.Duration(l.Normalized().MaxIdleMinutes) * time.Minute
}

// EvictionCause 是"为什么淘汰它"。两个原因分开报，因为运维要能区分
// "内存压力"（有人在开新会话）与"坐冷板凳"（没人管它）。
type EvictionCause string

// 淘汰原因取值。
const (
	// EvictionOverCapacity：活宿主数超过 MaxLiveHosts，按 LastActiveAt 最旧先走。
	EvictionOverCapacity EvictionCause = "over_capacity"
	// EvictionIdleTimeout：单个会话空闲超过 MaxIdleMinutes（即使没超容量也走）。
	EvictionIdleTimeout EvictionCause = "idle_timeout"
	// EvictionRequested：驱动显式 session.evict（人要把这个会话退出内存）。
	EvictionRequested EvictionCause = "requested"
)

// LRUCandidate 是一次判定的输入行。
//
// LastActiveAt 语义是"最后一次**真实活动**的时刻"（回合开始 / 事件追加）。
// 零值表示"从未有过活动"，按最旧处理（比任何时刻都旧）。
type LRUCandidate struct {
	SessionID    string
	LastActiveAt time.Time
	// Busy 是非空的"不可淘汰"理由；非空即跳过（不进结果）。
	Busy []contracthub.BusyReason
}

// EvictionDecision 是一条淘汰决定（只描述，不执行）。
type EvictionDecision struct {
	SessionID    string                   `json:"session_id"`
	Cause        EvictionCause            `json:"cause"`
	LastActiveAt time.Time                `json:"last_active_at"`
	Busy         []contracthub.BusyReason `json:"busy,omitempty"`
	// LiveAfter 是"按本次决定淘汰之后剩下的活宿主数"（判据 1 的证据面）。
	LiveAfter int `json:"live_after"`
}

// SelectEvictions 选出本轮该淘汰的会话，按"先空闲超时、再容量超额"的顺序确定原因，
// 结果按 LastActiveAt 升序（最久未活动的在前）。
//
// candidates 必须**只包含当前挂着活宿主的会话**：没有宿主的会话没有可淘汰的进程，
// 把它们算进来会让容量判断永远偏大。
func SelectEvictions(candidates []LRUCandidate, now time.Time, limits LRULimits) []EvictionDecision {
	limits = limits.Normalized()
	idle := limits.IdleWindow()

	ordered := make([]LRUCandidate, len(candidates))
	copy(ordered, candidates)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].LastActiveAt.Equal(ordered[j].LastActiveAt) {
			return ordered[i].SessionID < ordered[j].SessionID
		}
		return ordered[i].LastActiveAt.Before(ordered[j].LastActiveAt)
	})

	decided := make(map[string]EvictionCause, len(ordered))
	decisions := make([]EvictionDecision, 0, len(ordered))
	live := len(ordered)

	// 第一轮：空闲超时。它不看容量——15 分钟没人用的会话即使没超上限也该退场。
	for _, candidate := range ordered {
		if isBusy(candidate) {
			continue
		}
		if !now.IsZero() && now.Sub(candidate.LastActiveAt) >= idle {
			decided[candidate.SessionID] = EvictionIdleTimeout
			live--
			decisions = append(decisions, EvictionDecision{
				SessionID: candidate.SessionID, Cause: EvictionIdleTimeout,
				LastActiveAt: candidate.LastActiveAt, LiveAfter: live,
			})
		}
	}

	// 第二轮：容量超额。最旧的先走；busy 的一律跳过，宁可超上限也不杀活。
	for _, candidate := range ordered {
		if live <= limits.MaxLiveHosts {
			break
		}
		if isBusy(candidate) {
			continue
		}
		if _, already := decided[candidate.SessionID]; already {
			continue
		}
		decided[candidate.SessionID] = EvictionOverCapacity
		live--
		decisions = append(decisions, EvictionDecision{
			SessionID: candidate.SessionID, Cause: EvictionOverCapacity,
			LastActiveAt: candidate.LastActiveAt, LiveAfter: live,
		})
	}

	sort.Slice(decisions, func(i, j int) bool {
		if decisions[i].LastActiveAt.Equal(decisions[j].LastActiveAt) {
			return decisions[i].SessionID < decisions[j].SessionID
		}
		return decisions[i].LastActiveAt.Before(decisions[j].LastActiveAt)
	})
	return decisions
}

// isBusy 判断是否存在任一不可淘汰理由。
func isBusy(candidate LRUCandidate) bool {
	for _, reason := range candidate.Busy {
		if reason.IsKnown() {
			return true
		}
	}
	return false
}

// Evictable 判断单个会话现在是否可淘汰（供 session.evict 的显式请求复用同一口径）。
// 返回 false 时 cause 为零值。
func Evictable(candidate LRUCandidate, now time.Time, limits LRULimits) (bool, EvictionCause) {
	if isBusy(candidate) {
		return false, ""
	}
	if !now.IsZero() && now.Sub(candidate.LastActiveAt) >= limits.IdleWindow() {
		return true, EvictionIdleTimeout
	}
	return true, ""
}
