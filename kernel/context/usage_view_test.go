package context_runtime

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/context/prefixprobe"
	task_context "github.com/RedHuang-0622/seelex/kernel/task"
)

// usageStubTasks 只实现用量读面真正调用的两个计数方法；其余 TaskPort 方法
// 经内嵌接口置 nil，调到即 panic（测试内不该被调到）。
type usageStubTasks struct {
	TaskPort
}

func (s usageStubTasks) TokenCounterName() string        { return "stub-counter" }
func (s usageStubTasks) CountTextTokens(text string) int { return len(text) }

// TestBuildContextUsageZonesOrderContract：分段顺序是契约——system → compacted
// → tool_schema → history → current_input → board，前端按此序渲染不重排；
// protected_window 与 tail 合并为 history（plan 尾属于历史侧）。
func TestBuildContextUsageZonesOrderContract(t *testing.T) {
	zones := []ContextZone{
		{Kind: ZoneInput, Tokens: 120, Messages: 1},
		{Kind: ZoneStable, Tokens: 9000, Messages: 3},
		{Kind: ZoneCompacted, Tokens: 4000, Messages: 1},
		{Kind: ZoneProtected, Tokens: 60000, Messages: 40},
		{Kind: ZoneTail, Tokens: 700, Messages: 1},
	}
	got := buildContextUsageZones(zones, 3200, &dto.ContextUsageZone{
		Kind: "board", Tokens: 1500, Messages: 5, Injected: false, Source: "estimated",
	})
	want := []struct {
		kind     string
		tokens   int
		messages int
		injected bool
	}{
		{"system", 9000, 3, true},
		{"compacted", 4000, 1, true},
		{"tool_schema", 3200, 0, true},
		{"history", 60700, 41, true},
		{"current_input", 120, 1, true},
		{"board", 1500, 5, false},
	}
	if len(got) != len(want) {
		t.Fatalf("分段数 = %d，want %d", len(got), len(want))
	}
	for index, expected := range want {
		zone := got[index]
		if zone.Kind != expected.kind || zone.Tokens != expected.tokens ||
			zone.Messages != expected.messages || zone.Injected != expected.injected {
			t.Fatalf("分段 %d = %+v，want kind=%s tokens=%d messages=%d injected=%t",
				index, zone, expected.kind, expected.tokens, expected.messages, expected.injected)
		}
	}
}

// TestBuildContextUsageZonesWithoutBoard：board 读面未装配（nil）时 board 段
// 诚实缺席，不产出零值占位。
func TestBuildContextUsageZonesWithoutBoard(t *testing.T) {
	zones := []ContextZone{
		{Kind: ZoneStable, Tokens: 9000, Messages: 3},
		{Kind: ZoneProtected, Tokens: 60000, Messages: 40},
	}
	got := buildContextUsageZones(zones, 100, nil)
	if len(got) != 5 {
		t.Fatalf("分段数 = %d，want 5（核心五段固定形状，board 段缺席）", len(got))
	}
	for _, zone := range got {
		if zone.Kind == "board" {
			t.Fatalf("board 读面未装配时不得出现 board 段: %+v", zone)
		}
	}
}

// TestBoardUsageZoneEstimatesActiveRows：board 粗估来自 active 行集文本
// （2026-11-07 裁决：未注入不计占用，Injected 恒 false）。
func TestBoardUsageZoneEstimatesActiveRows(t *testing.T) {
	coordinator := &Coordinator{
		tasks: usageStubTasks{},
		boards: func(sessionID string) []model.BoardSnapshot {
			return []model.BoardSnapshot{{
				Board: model.BoardTask,
				Rows: []model.WorkItem{
					{Task: "fix driver budget", Description: "resume/delete 走唤醒预算"},
					{Task: "ship panel", Description: ""},
				},
			}}
		},
	}
	zone := coordinator.boardUsageZone("s1")
	if zone == nil {
		t.Fatal("boardUsageZone = nil，want 粗估段")
	}
	if zone.Kind != "board" || zone.Injected {
		t.Fatalf("board 段 = %+v，want kind=board injected=false", zone)
	}
	// 计数注入是 len(text) + 行级信封（M2 校准：每行 +4）。
	if zone.Tokens != len("fix driver budget\nresume/delete 走唤醒预算\nship panel\n")+2*boardRowEnvelopeTokens {
		t.Fatalf("board 粗估 tokens = %d，want 行集文本长度 + 行级信封", zone.Tokens)
	}
}

// TestContextUsageViewForNilWhenNeverAssembled：未装配过的会话返回 nil，
// 前端整块退场（不伪造空视图）。
func TestContextUsageViewForNilWhenNeverAssembled(t *testing.T) {
	coordinator := &Coordinator{tasks: usageStubTasks{}}
	if view := coordinator.ContextUsageViewFor("s-none"); view != nil {
		t.Fatalf("ContextUsageViewFor = %+v，want nil", view)
	}
}

// TestContextUsageViewForProjectsRecord：装配点留存的记录 → 读模型。
// 预算各线照抄装配时同一份 ContextBudget（判据与报表同一来源）。
func TestContextUsageViewForProjectsRecord(t *testing.T) {
	coordinator := &Coordinator{
		tasks: usageStubTasks{},
		boards: func(sessionID string) []model.BoardSnapshot {
			return []model.BoardSnapshot{{Rows: []model.WorkItem{{Task: "row-a"}}}}
		},
	}
	coordinator.recordContextUsage("s1", contextUsageRecord{
		zones: []ContextZone{
			{Kind: ZoneStable, Tokens: 9000, Messages: 3},
			{Kind: ZoneCompacted, Tokens: 4000, Messages: 1},
			{Kind: ZoneProtected, Tokens: 60000, Messages: 40},
			{Kind: ZoneTail, Tokens: 700, Messages: 1},
			{Kind: ZoneInput, Tokens: 120, Messages: 1},
		},
		toolSchemaTokens: 3200,
		budget: task_context.ContextBudget{
			Window: 200000, OutputReserve: 512, SafetyReserve: 20000,
			Budget: 179488, HardThreshold: 161539, TargetAfterCompaction: 116667,
		},
		estimated: 77020,
	})
	view := coordinator.ContextUsageViewFor("s1")
	if view == nil {
		t.Fatal("ContextUsageViewFor = nil，want 读模型")
	}
	if !view.Available || view.Counter != "stub-counter" || view.Estimated != 77020 {
		t.Fatalf("读模型头部 = %+v", view)
	}
	if view.Window != 200000 || view.Budget != 179488 || view.HardLine != 161539 ||
		view.TargetLine != 116667 || view.SafetyGap != 20000 || view.OutputReserve != 512 {
		t.Fatalf("预算各线 = %+v，want 与装配同一份 ContextBudget", view)
	}
	if len(view.Zones) != 6 {
		t.Fatalf("分段数 = %d，want 6（四区映射 + tool_schema + board）", len(view.Zones))
	}
	if view.Zones[len(view.Zones)-1].Kind != "board" || view.Zones[len(view.Zones)-1].Injected {
		t.Fatalf("board 段 = %+v，want 末位且未注入", view.Zones[len(view.Zones)-1])
	}
}

type usageCacheStubTasks struct {
	usageStubTasks
	compactedEpoch           uint64
	actualPromptTokens       int
	cachedInputTokens        int
	cacheCreationInputTokens int
	l1Stats                  task_context.ContextL1Stats
}

func (s usageCacheStubTasks) ContextUsageFactsFor(string) (uint64, int, bool) {
	return s.compactedEpoch, s.actualPromptTokens, true
}

func (s usageCacheStubTasks) ContextCacheUsageFactsFor(string) (int, int, bool) {
	return s.cachedInputTokens, s.cacheCreationInputTokens, true
}

func (s usageCacheStubTasks) RecordContextL1(string, task_context.ContextL1Snapshot) task_context.ContextL1Stats {
	return s.l1Stats
}

func (s usageCacheStubTasks) ResumeContextL1(string, prefixprobe.Key, []model.TranscriptEvent, int, uint64) (task_context.ContextL1Snapshot, bool) {
	return task_context.ContextL1Snapshot{}, false
}

func (s usageCacheStubTasks) ContextL1For(string) (task_context.ContextL1Snapshot, bool) {
	return task_context.ContextL1Snapshot{}, true
}

func (s usageCacheStubTasks) ContextL1StatsFor(string) task_context.ContextL1Stats {
	return s.l1Stats
}

func (s usageCacheStubTasks) ContextCacheViewFor(string) *dto.ContextCacheView {
	return nil
}

func (s usageCacheStubTasks) TokenGeneration() uint64 { return 1 }

func TestUsageViewComputesCacheHitRatio(t *testing.T) {
	coordinator := &Coordinator{
		tasks: usageCacheStubTasks{
			compactedEpoch:           2,
			actualPromptTokens:       1000,
			cachedInputTokens:        750,
			cacheCreationInputTokens: 100,
			l1Stats: task_context.ContextL1Stats{
				Last:        "miss",
				LastChanged: []string{"tools_epoch"},
			},
		},
	}
	coordinator.recordContextUsage("s-cache", contextUsageRecord{
		budget: task_context.ContextBudget{Window: 128000, Budget: 100000},
	})
	view := coordinator.ContextUsageViewFor("s-cache")
	if view == nil {
		t.Fatal("ContextUsageViewFor = nil")
	}
	if view.CachedInputTokens != 750 || view.CacheCreationInputTokens != 100 {
		t.Fatalf("cache tokens = (%d, %d), want (750, 100)", view.CachedInputTokens, view.CacheCreationInputTokens)
	}
	if view.CacheHitRatio != 0.75 {
		t.Fatalf("CacheHitRatio = %v, want 0.75", view.CacheHitRatio)
	}
	if len(view.PrefixMissFields) != 1 || view.PrefixMissFields[0] != "tools_epoch" {
		t.Fatalf("PrefixMissFields = %v, want [tools_epoch]", view.PrefixMissFields)
	}
}
