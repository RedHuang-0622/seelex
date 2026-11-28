package dot

import (
	"sort"
	"time"
)

// ownership_lru.go —— 未巩固热会话的 **LRU + TTL 热脏候选池**（v30 M1，裁决 2，
// S11）：刚聊完尚未跑 Dream 的会话按「内容指纹未巩固（HeadHash != DigestHash）
// 且最近活跃在 TTL 内且位于 LRU Top-K」纳入跨会话检索候选；超期或超容量自动
// 滑出。Dream 刷新 DigestHash 后立即移出脏池（幂等逃逸判据就在比较里）。

const (
	// DefaultDirtyTTL 是热脏候选的活跃时限（裁决 2：缺省 24h）。
	DefaultDirtyTTL = 24 * time.Hour
	// DefaultMaxDirtyLRU 是热脏候选池容量（裁决 2：缺省 Top-8）。
	DefaultMaxDirtyLRU = 8
)

// SessionContentHashLookup 回答"这条会话当前的内容指纹是什么"：脏判据的输入。
// 生产实现（M2 的 dot_session_digest_lookup 工具链）用与 Dream 相同的确定性
// transcript 摘要算法计算——同一份判据（摘要哈希）在两处复算，不许出现第二套。
// known=false = 会话已不存在（滑出候选池，不猜）。
type SessionContentHashLookup func(sessionID string) (contentHash string, headSeq uint64, known bool)

// SelectHotDirtySessions 返回按最近活跃排序的 Top-K 热脏候选。
//
// 判据（每条都可独立验证）：
//  1. 脏 = lookup 的当前指纹 != DigestContentHash（含从未跑过 Dream 的空值）；
//  2. 热 = LastTouchedAt 在 TTL 内（零值 = 从未活跃 = 不候选）；
//  3. LRU = 按 LastTouchedAt 降序取前 max 条（max<=0 = 用 DefaultMaxDirtyLRU）；
//  4. 会话已不存在（known=false）= 不候选。
func SelectHotDirtySessions(records []Ownership, lookup SessionContentHashLookup, now time.Time, ttl time.Duration, max int) []Ownership {
	if lookup == nil {
		return nil
	}
	if ttl <= 0 {
		ttl = DefaultDirtyTTL
	}
	if max <= 0 {
		max = DefaultMaxDirtyLRU
	}
	hot := make([]Ownership, 0, len(records))
	for _, rec := range records {
		if rec.LastTouchedAt.IsZero() || now.Sub(rec.LastTouchedAt) > ttl {
			continue
		}
		headHash, _, known := lookup(rec.SessionID)
		if !known || headHash == rec.DigestContentHash {
			continue
		}
		hot = append(hot, rec)
	}
	sort.SliceStable(hot, func(i, j int) bool { return hot[i].LastTouchedAt.After(hot[j].LastTouchedAt) })
	if len(hot) > max {
		hot = hot[:max]
	}
	return hot
}
