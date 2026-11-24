package dto

// ContextUsageView 是当前会话上下文占用的分段读模型（回合级派生投影，随
// runtime 投影每回合至多推进一次 revision；先例与口径同 ContextCacheView）。
//
// 设计裁决见 docs/2026-11-07-context-usage-panel/plan.md：
//   - 传输走快照投影（单写者读模型），不走按需 RPC；
//   - 统计口径是会话粒度，只报当前会话，不跨会话聚合；
//   - 缓存命中读数刻意不在本视图（本期不做，预留位在 UI 层）；
//   - 工具调用统计继续走 ToolRecordBoard RPC，不在这里重复。
type ContextUsageView struct {
	Available bool `json:"available"`
	// Window/Budget/HardLine/TargetLine/SafetyGap/OutputReserve 是装配时同一份
	// ContextBudget 的直读（判据与报表同一来源，不允许前端重算第二份公式）。
	Window        int    `json:"window"`
	Budget        int    `json:"budget"`
	HardLine      int    `json:"hard_line"`
	TargetLine    int    `json:"target_line"`
	SafetyGap     int    `json:"safety_gap"`
	OutputReserve int    `json:"output_reserve,omitempty"`
	CompactSeq    uint64 `json:"compact_seq,omitempty"`
	// Estimated 是校准后的整条请求估算；Actual 是最近一次 provider 真实
	// usage 的 prompt tokens（0 = 本会话尚无真实回执）。
	Estimated                int      `json:"estimated_prompt"`
	Actual                   int      `json:"actual_prompt,omitempty"`
	CachedInputTokens        int      `json:"cached_input_tokens,omitempty"`
	CacheCreationInputTokens int      `json:"cache_creation_input_tokens,omitempty"`
	CacheHitRatio            float64  `json:"cache_hit_ratio,omitempty"`
	PrefixMissFields         []string `json:"prefix_miss_fields,omitempty"`
	Counter                  string   `json:"counter,omitempty"`
	UpdatedAt                string   `json:"updated_at,omitempty"`
	// Zones 是柱状图分段。顺序是契约：system → compacted → tool_schema →
	// history → current_input → board；前端按此序渲染，不重排、不插段。
	// 剩余上下文、压缩触发线与幻觉缓冲不进 zones：由前端从 Window/Budget/
	// HardLine 推导（同一条公式，唯一实现仍在这份 DTO 的字段语义里）。
	Zones []ContextUsageZone `json:"zones"`
}

// ContextUsageZone 是柱状图的一个分段。
type ContextUsageZone struct {
	// Kind 词表：system | compacted | tool_schema | history | current_input | board。
	Kind string `json:"kind"`
	// Injected=false 的分段（board 粗估）可见但**不计入**占用百分比与压缩
	// 触发线判定（2026-11-07 裁决）。
	Injected bool `json:"injected"`
	Tokens   int  `json:"tokens"`
	Messages int  `json:"messages,omitempty"`
	// Source 词表：estimated（事前估算）| calibrated（校准后）。本期全为
	// estimated；provider 真值口径（cached_tokens）在 M3 前不存在。
	Source string `json:"source,omitempty"`
}

// CompactionLatencyStats 是被动压缩（自动路径）兑换时延的聚合读面：有界样本
// 环上的 p50/p90/p99，按 total 口径（触发 → 兑换完成）。分段（prepare /
// swap_wait / total）的逐轮耗时走完成日志，不进这份 wire——快照只暴露一组，
// 避免上下文面板膨胀。owner：kernel/context（压缩域）。
//
// 显式 /compact 语义不同、刻意不进分布（会污染 p99）；空样本时 Samples=0、
// 三个分位为 0，前端按 "—" 渲染。
type CompactionLatencyStats struct {
	Samples int   `json:"samples"`
	P50MS   int64 `json:"p50_ms"`
	P90MS   int64 `json:"p90_ms"`
	P99MS   int64 `json:"p99_ms"`
}
