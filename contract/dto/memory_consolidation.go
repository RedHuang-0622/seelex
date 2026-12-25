package dto

import (
	"fmt"
	"strings"
	"time"
)

// MemorySourceKind 表示记忆条目的来源类型（封闭词表，见 memory-system-v2.md §1.3.1）。
type MemorySourceKind string

const (
	// MemorySourceSession 表示来自普通项目会话的热缓存收敛。
	MemorySourceSession MemorySourceKind = "session"
	// MemorySourceL1Promotion 表示由项目 L1 收敛时即时升格至全局 L2 的通则。
	MemorySourceL1Promotion MemorySourceKind = "l1_promotion"
	// MemorySourceDotChat 表示来自 Dot 与用户直接对话的 3 分钟热窗收敛。
	MemorySourceDotChat MemorySourceKind = "dot_chat"
	// MemorySourceManagedWorker 表示来自受 Dot 管辖 Worker 的 L1 增量与交付摘要。
	MemorySourceManagedWorker MemorySourceKind = "managed_worker"
)

var knownMemorySourceKinds = []MemorySourceKind{
	MemorySourceSession,
	MemorySourceL1Promotion,
	MemorySourceDotChat,
	MemorySourceManagedWorker,
}

// MemorySourceKinds 返回全部合法的记忆来源类型词表副本。
func MemorySourceKinds() []MemorySourceKind {
	return append([]MemorySourceKind(nil), knownMemorySourceKinds...)
}

// IsKnownMemorySourceKind 校验字符串是否属于封闭词表。
func IsKnownMemorySourceKind(kind string) bool {
	for _, k := range knownMemorySourceKinds {
		if string(k) == kind {
			return true
		}
	}
	return false
}

// MemoryConsolidationConfig 是记忆系统 v2（方案 E+）的运行参数契约。
type MemoryConsolidationConfig struct {
	Enabled              bool          `json:"enabled"`
	IdleCooldown         time.Duration `json:"idle_cooldown"`
	CacheTTL             time.Duration `json:"cache_ttl"`
	SafetyMargin         time.Duration `json:"safety_margin"`
	MaxConcurrentSlots   int           `json:"max_concurrent_slots"`
	MinHashHighThreshold float64       `json:"minhash_high_threshold"`
	MinHashMidThreshold  float64       `json:"minhash_mid_threshold"`
	ACTRDecay            float64       `json:"actr_decay"`
	AccountOverride      string        `json:"account_override,omitempty"`
}

// DefaultMemoryConsolidationConfig 返回方案 E+ 的默认运行参数：
// 3 分钟冷却、5 分钟 KV-Cache TTL、20 秒安全余量、2 并发槽、
// MinHash 高/中阈值 0.85/0.35、ACT-R 衰减率 d=0.5。
func DefaultMemoryConsolidationConfig() MemoryConsolidationConfig {
	return MemoryConsolidationConfig{
		Enabled:              true,
		IdleCooldown:         180 * time.Second,
		CacheTTL:             300 * time.Second,
		SafetyMargin:         20 * time.Second,
		MaxConcurrentSlots:   2,
		MinHashHighThreshold: 0.85,
		MinHashMidThreshold:  0.35,
		ACTRDecay:            0.5,
	}
}

// Validate 校验收敛配置参数的合法性。
func (c MemoryConsolidationConfig) Validate() error {
	if c.IdleCooldown < 0 {
		return fmt.Errorf("dto: memory_consolidation idle_cooldown must be >= 0, got %s", c.IdleCooldown)
	}
	if c.CacheTTL <= 0 {
		return fmt.Errorf("dto: memory_consolidation cache_ttl must be > 0, got %s", c.CacheTTL)
	}
	if c.SafetyMargin < 0 {
		return fmt.Errorf("dto: memory_consolidation safety_margin must be >= 0, got %s", c.SafetyMargin)
	}
	if c.SafetyMargin >= c.CacheTTL {
		return fmt.Errorf("dto: memory_consolidation safety_margin (%s) must be < cache_ttl (%s)", c.SafetyMargin, c.CacheTTL)
	}
	if c.MaxConcurrentSlots < 1 {
		return fmt.Errorf("dto: memory_consolidation max_concurrent_slots must be >= 1, got %d", c.MaxConcurrentSlots)
	}
	if c.MinHashMidThreshold < 0 || c.MinHashMidThreshold > 1 {
		return fmt.Errorf("dto: memory_consolidation minhash_mid_threshold must be in [0, 1], got %v", c.MinHashMidThreshold)
	}
	if c.MinHashHighThreshold < 0 || c.MinHashHighThreshold > 1 {
		return fmt.Errorf("dto: memory_consolidation minhash_high_threshold must be in [0, 1], got %v", c.MinHashHighThreshold)
	}
	if c.MinHashMidThreshold > c.MinHashHighThreshold {
		return fmt.Errorf("dto: memory_consolidation minhash_mid_threshold (%v) must be <= minhash_high_threshold (%v)",
			c.MinHashMidThreshold, c.MinHashHighThreshold)
	}
	if c.ACTRDecay <= 0 || c.ACTRDecay >= 1 {
		return fmt.Errorf("dto: memory_consolidation actr_decay must be in (0, 1), got %v", c.ACTRDecay)
	}
	return nil
}

// MemorySourceRef 钉死记忆条目的原文溯源坐标：(session_id, [event_from, event_to])。
type MemorySourceRef struct {
	SessionID string `json:"session_id"`
	EventFrom uint64 `json:"event_from"`
	EventTo   uint64 `json:"event_to"`
}

// IsZero 报告溯源引用是否为空零值（兼容旧账本行）。
func (r MemorySourceRef) IsZero() bool {
	return r.SessionID == "" && r.EventFrom == 0 && r.EventTo == 0
}

// Validate 校验溯源区间的端点顺序。
func (r MemorySourceRef) Validate() error {
	if r.IsZero() {
		return nil
	}
	if strings.TrimSpace(r.SessionID) == "" {
		return fmt.Errorf("dto: memory source_ref requires session_id when event range is set")
	}
	if r.EventTo > 0 && r.EventFrom > r.EventTo {
		return fmt.Errorf("dto: memory source_ref event_from (%d) > event_to (%d)", r.EventFrom, r.EventTo)
	}
	return nil
}

// RationalKey 表示 Stern-Brocot 既约正有理序键 p/q（gcd(p, q) = 1），
// 用于条目拆分与多源并发归并时的 O(1) 无冲突插槽。
type RationalKey struct {
	P uint64 `json:"p"`
	Q uint64 `json:"q"`
}

// IsZero 报告有理序键是否未分配（零值兼容旧账本行）。
func (k RationalKey) IsZero() bool {
	return k.P == 0 && k.Q == 0
}

// Valid 报告有理序键是否为合法正有理数（P > 0 且 Q > 0）。
func (k RationalKey) Valid() bool {
	return k.P > 0 && k.Q > 0
}

// MemoryActivation 记录单条记忆的 ACT-R 幂律激活统计，用于容量逼近上限时的冷归档排序。
type MemoryActivation struct {
	Hits       uint32 `json:"hits"`
	LastUsedTS int64  `json:"last_used_ts"`
}

// MemoryRangeQuery 表示按逻辑行号闭区间与条件过滤的记忆检索请求。
type MemoryRangeQuery struct {
	LineFrom   uint64           `json:"line_from,omitempty"`
	LineTo     uint64           `json:"line_to,omitempty"`
	Contains   string           `json:"contains,omitempty"`
	Kind       string           `json:"kind,omitempty"`
	SourceKind MemorySourceKind `json:"source_kind,omitempty"`
	Limit      int              `json:"limit,omitempty"`
}

// Validate 校验范围查询的端点、来源词表与上限。
func (q MemoryRangeQuery) Validate() error {
	if q.LineTo > 0 && q.LineFrom > q.LineTo {
		return fmt.Errorf("dto: memory range query line_from (%d) > line_to (%d)", q.LineFrom, q.LineTo)
	}
	if q.Limit < 0 {
		return fmt.Errorf("dto: memory range query limit must be >= 0, got %d", q.Limit)
	}
	if q.SourceKind != "" && !IsKnownMemorySourceKind(string(q.SourceKind)) {
		return fmt.Errorf("dto: memory range query unknown source_kind %q", q.SourceKind)
	}
	return nil
}

// MemoryConsolidationSkipItem 记录单次收敛中被跳过的候选条目与原因。
type MemoryConsolidationSkipItem struct {
	ID     string `json:"id"`
	Title  string `json:"title,omitempty"`
	Reason string `json:"reason"`
}

// MemoryConsolidationReport 记录单次异步记忆收敛的完整审计结果。
type MemoryConsolidationReport struct {
	ConsolidationID string                        `json:"consolidation_id"`
	Scope           string                        `json:"scope"`
	ProjectID       string                        `json:"project_id,omitempty"`
	DotID           string                        `json:"dot_id,omitempty"`
	SessionID       string                        `json:"session_id,omitempty"`
	SourceKind      MemorySourceKind              `json:"source_kind,omitempty"`
	LineFrom        uint64                        `json:"line_from,omitempty"`
	LineTo          uint64                        `json:"line_to,omitempty"`
	WarmCacheHit    bool                          `json:"warm_cache_hit"`
	DegradedToDelta bool                          `json:"degraded_to_delta,omitempty"`
	SkippedReason   string                        `json:"skipped_reason,omitempty"`
	Added           []string                      `json:"added,omitempty"`
	Updated         []string                      `json:"updated,omitempty"`
	Removed         []string                      `json:"removed,omitempty"`
	PromotedL2      []string                      `json:"promoted_l2,omitempty"`
	MarkedRecheck   []string                      `json:"marked_recheck,omitempty"`
	Skipped         []MemoryConsolidationSkipItem `json:"skipped,omitempty"`
	UsedTokens      int                           `json:"used_tokens,omitempty"`
	DurationMS      int64                         `json:"duration_ms,omitempty"`
	Rollbacked      bool                          `json:"rollbacked,omitempty"`
	Error           string                        `json:"error,omitempty"`
	StartedAt       time.Time                     `json:"started_at,omitempty"`
	FinishedAt      time.Time                     `json:"finished_at,omitempty"`
}

// MemoryQueueDepth 描述单条分区串行队列（project:<pid> / dot:<dot_id> / global）的深度与合并统计。
type MemoryQueueDepth struct {
	QueueKey  string `json:"queue_key"`
	Pending   int    `json:"pending"`
	Coalesced uint64 `json:"coalesced,omitempty"`
	Active    bool   `json:"active"`
}

// MemoryL2DedupeStats 描述 L2 全局单 FIFO 队列的 MinHash 三档判重累计统计。
type MemoryL2DedupeStats struct {
	TotalCandidates uint64 `json:"total_candidates"`
	MergedRefOnly   uint64 `json:"merged_ref_only"`
	MergedSemantic  uint64 `json:"merged_semantic"`
	InsertedFresh   uint64 `json:"inserted_fresh"`
}

// MemoryConsolidationStatus 描述 seelex-memoryd 的实时队列、并发槽、暂停域与 L2 去重状态。
type MemoryConsolidationStatus struct {
	Running            bool                       `json:"running"`
	DaemonPID          int                        `json:"daemon_pid,omitempty"`
	ActiveRuns         int                        `json:"active_runs"`
	MaxConcurrentSlots int                        `json:"max_concurrent_slots"`
	Queues             []MemoryQueueDepth         `json:"queues,omitempty"`
	PausedScopes       []string                   `json:"paused_scopes,omitempty"`
	LastRun            *MemoryConsolidationReport `json:"last_run,omitempty"`
	LastError          string                     `json:"last_error,omitempty"`
	L2Dedupe           MemoryL2DedupeStats        `json:"l2_dedupe"`
	UpdatedAt          time.Time                  `json:"updated_at,omitempty"`
}
