package integration

import (
	"context"
	"testing"
	"time"
)

// TestContextCompactionStatsProjection：自动路径兑换落样本后，快照
// runtime.context_compaction_stats 必须在（D10-b 读面），samples 与分位
// 一致；空样本不出 wire（前端 "—" 的前提）。
//
// 最小运行：
//
//	go test ./application/assembly/integration -run TestContextCompactionStatsProjection -v -count=1
func TestContextCompactionStatsProjection(t *testing.T) {
	// 空样本：投影必须缺席（wire 最小；前端按 "—" 语义整块不渲染）。
	runtime := &asyncReadbackRuntime{
		compactionIndexRuntime: compactionIndexRuntime{
			runtimeWithContextLimits: runtimeWithContextLimits{fakeRuntime: &fakeRuntime{}, window: 200_000, output: 8_192},
			recorder:                 &compactionIndexRecorder{},
		},
	}
	service, sessionID := asyncCompactionFixture(t, "task-async-stats-empty", runtime)
	if stats := service.components.view.
		CollectRuntimeProjectionFor(context.Background(), sessionID).Runtime.ContextCompactionStats; stats != nil {
		t.Fatalf("空样本时 runtime.context_compaction_stats 必须缺席: %+v", stats)
	}

	// 一次真实兑换 → 样本落环 → 投影在且分位一致。
	service.components.context.MaybeScheduleAsyncCompaction(sessionID)
	waitForAsyncCondition(t, "Phase A ready", 5*time.Second, func() bool {
		return runtime.readbackCount() >= 1
	})
	waitForAsyncCondition(t, "async swap", 5*time.Second, func() bool {
		return service.components.context.BeginAsyncSwapIfReady(sessionID, "task-async-stats-empty")
	})

	stats := service.components.view.
		CollectRuntimeProjectionFor(context.Background(), sessionID).Runtime.ContextCompactionStats
	if stats == nil {
		t.Fatal("兑换完成后 runtime.context_compaction_stats 缺席：viewstate 投影或装配接线断了")
	}
	if stats.Samples != 1 {
		t.Fatalf("Samples = %d, want 1 (只记自动路径，一次兑换一条样本)", stats.Samples)
	}
	if stats.P50MS < 0 || stats.P90MS < stats.P50MS || stats.P99MS < stats.P90MS {
		t.Fatalf("分位次序必须单调不减 p50≤p90≤p99: %+v", stats)
	}
}
