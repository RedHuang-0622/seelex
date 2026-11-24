package context_runtime

import (
	"log"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	task_context "github.com/RedHuang-0622/seelex/kernel/task"
)

// 本文件是「会话上下文用量读面」的 owner 实现（设计裁决：
// docs/2026-11-07-context-usage-panel/plan.md §5）。装配点把当轮的分区事实
// 留存成覆盖式快照，前端投影经 ContextUsageViewFor 读取——判据与报表读
// 同一份记录，不再各算一份（layout.go 的同一条纪律）。
//
// 口径边界（不粉饰，与 ContextZones 相同）：stable_prefix 的 token 是下界
// ——框架装配器在下游渲染的 project / memory 栈块不进本结构。tool_schema
// 用「含工具的固定装配 − 不含工具的固定装配」差分得出，同一计数器两次
// 调用，不引入第二份判据。

// 柱状图分段 kind 词表（协议字面量；顺序契约见 dto.ContextUsageView.Zones）。
const (
	UsageZoneSystem       = "system"
	UsageZoneCompacted    = "compacted"
	UsageZoneToolSchema   = "tool_schema"
	UsageZoneHistory      = "history"
	UsageZoneCurrentInput = "current_input"
	UsageZoneBoard        = "board"
)

// boardRowEnvelopeTokens 是 board 粗估的行级信封预留（M2 校准；见
// boardUsageZone 注释）。
const boardRowEnvelopeTokens = 4

// contextUsageRecord 是一次装配留存的用量快照（每会话一份，覆盖式）。
type contextUsageRecord struct {
	at               time.Time
	zones            []ContextZone
	toolSchemaTokens int
	budget           task_context.ContextBudget
	estimated        int
}

// usageFactsPort 是执行态事实（compact seq / 真实 usage）的窄端口。可选：
// 调用方类型断言探测（与 SessionLocator 同一姿势），kernel/task Coordinator
// 是唯一生产实现；探测失败时读模型相应字段为零值，不报错。
type usageFactsPort interface {
	ContextUsageFactsFor(sessionID string) (compactedEpoch uint64, actualPromptTokens int, ok bool)
}

// cacheUsageFactsPort 是最近一次真实 usage 中缓存命中/写入 token 数的窄端口。
type cacheUsageFactsPort interface {
	ContextCacheUsageFactsFor(sessionID string) (cachedInputTokens, cacheCreationInputTokens int, ok bool)
}

// recordContextUsage 在装配点留存当轮用量快照（覆盖式；usageMu 只护这张
// map，生命周期与 pushLocks 同口径——条目上限即会话数）。
func (c *Coordinator) recordContextUsage(sessionID string, record contextUsageRecord) {
	c.usageMu.Lock()
	defer c.usageMu.Unlock()
	if c.lastUsage == nil {
		c.lastUsage = make(map[string]contextUsageRecord)
	}
	c.lastUsage[sessionID] = record
}

// ContextUsageViewFor 返回指定会话最近一次装配的用量读模型；未装配过 →
// nil（前端整块退场，不伪造空视图）。
func (c *Coordinator) ContextUsageViewFor(sessionID string) *dto.ContextUsageView {
	c.usageMu.Lock()
	record, ok := c.lastUsage[sessionID]
	c.usageMu.Unlock()
	if !ok {
		return nil
	}
	view := &dto.ContextUsageView{
		Available:     true,
		Window:        record.budget.Window,
		Budget:        record.budget.Budget,
		HardLine:      record.budget.HardThreshold,
		TargetLine:    record.budget.TargetAfterCompaction,
		SafetyGap:     record.budget.SafetyReserve,
		OutputReserve: record.budget.OutputReserve,
		Estimated:     record.estimated,
		Counter:       c.tasks.TokenCounterName(),
		UpdatedAt:     record.at.UTC().Format(time.RFC3339),
	}
	if port, ok := c.tasks.(usageFactsPort); ok {
		view.CompactSeq, view.Actual, _ = port.ContextUsageFactsFor(sessionID)
	}
	if port, ok := c.tasks.(cacheUsageFactsPort); ok {
		view.CachedInputTokens, view.CacheCreationInputTokens, _ = port.ContextCacheUsageFactsFor(sessionID)
	}
	if view.Actual > 0 && view.CachedInputTokens > 0 {
		ratio := float64(view.CachedInputTokens) / float64(view.Actual)
		if ratio > 1 {
			ratio = 1
		}
		view.CacheHitRatio = ratio
	}
	if store := c.contextL1Store(); store != nil {
		if stats := store.ContextL1StatsFor(sessionID); stats.Last != "hit" && len(stats.LastChanged) > 0 {
			view.PrefixMissFields = append([]string(nil), stats.LastChanged...)
			log.Printf("[context-cache] session=%s prefix_key_changed fields=%v hit_ratio=%.3f cached=%d actual=%d",
				sessionID, view.PrefixMissFields, view.CacheHitRatio, view.CachedInputTokens, view.Actual)
		}
	}
	view.Zones = buildContextUsageZones(record.zones, record.toolSchemaTokens, c.boardUsageZone(sessionID))
	return view
}

// buildContextUsageZones 把装配四区映射进柱状图分段（纯函数）：分段顺序是
// 契约（见 DTO 注释）；protected_window 与 tail 合并为 history——plan 尾在
// 柱状图上属于历史侧；board 段由调用方注入（nil = 读面未装配，诚实缺席）。
func buildContextUsageZones(zones []ContextZone, toolSchemaTokens int, board *dto.ContextUsageZone) []dto.ContextUsageZone {
	byKind := make(map[string]ContextZone, len(zones))
	for _, zone := range zones {
		byKind[zone.Kind] = zone
	}
	history := byKind[ZoneProtected]
	tail := byKind[ZoneTail]
	stable := byKind[ZoneStable]
	compacted := byKind[ZoneCompacted]
	input := byKind[ZoneInput]
	result := []dto.ContextUsageZone{
		{Kind: UsageZoneSystem, Tokens: stable.Tokens, Messages: stable.Messages, Injected: true, Source: "estimated"},
		{Kind: UsageZoneCompacted, Tokens: compacted.Tokens, Messages: compacted.Messages, Injected: true, Source: "estimated"},
		{Kind: UsageZoneToolSchema, Tokens: toolSchemaTokens, Injected: true, Source: "estimated"},
		{Kind: UsageZoneHistory, Tokens: history.Tokens + tail.Tokens, Messages: history.Messages + tail.Messages, Injected: true, Source: "estimated"},
		{Kind: UsageZoneCurrentInput, Tokens: input.Tokens, Messages: input.Messages, Injected: true, Source: "estimated"},
	}
	if board != nil {
		result = append(result, *board)
	}
	return result
}

// boardUsageZone 把 work board 的 active 行集估算成一个未注入分段
// （2026-11-07 裁决：粗估可见、不计占用与触发线判定）。行集文本计数走
// TaskPort.CountTextTokens——与四区同一计数器，不引入第二份估算公式。
func (c *Coordinator) boardUsageZone(sessionID string) *dto.ContextUsageZone {
	if c.boards == nil {
		return nil
	}
	snapshots := c.boards(sessionID)
	texts := make([]string, 0, len(snapshots)*4)
	for _, board := range snapshots {
		for _, item := range board.Rows {
			texts = append(texts, item.Task+"\n"+item.Description)
		}
	}
	if len(texts) == 0 {
		return nil
	}
	// 行级信封开销（M2 校准）：board 行注入请求尾时每行是一条结构化记录，
	// 与 token_counter.CountMessage 的单条消息结构底噪同口径（同值不同概念：
	// 那是消息计数，这里是看板行信封——刻意不合并成一处，两者漂移方向不同）。
	return &dto.ContextUsageZone{
		Kind:     UsageZoneBoard,
		Tokens:   c.tasks.CountTextTokens(strings.Join(texts, "\n")) + boardRowEnvelopeTokens*len(texts),
		Messages: len(texts),
		Injected: false,
		Source:   "estimated",
	}
}
