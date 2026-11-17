package integration

import (
	"context"
	"testing"
	"time"
)

// TestAsyncCompactionLatencyBaseline：自动路径兑换时延的采样台架（B5 基线，
// 读数沉淀到 docs/test/2026-11-17-compaction-async-baseline.md）。同一会话跑
// 10 轮真实链路兑换（追加过线材料 → 收尾调度 → Phase A 制备 → 装配入口兑换
// → 落样本），最后从 stats 读面取 p50/p90/p99——所有非 LLM 段（状态机/估算/
// 装配重演/锚定/推帧/记录/落盘）都是生产路径；摘要段在夹具里是 fake readback
// （生产里该段由摘要 LLM 主导，占比与测量方法见基线文档）。
//
// 最小运行：
//
//	go test ./application/assembly/integration -run TestAsyncCompactionLatencyBaseline -v -count=1
func TestAsyncCompactionLatencyBaseline(t *testing.T) {
	const rounds = 10
	runtime := &asyncReadbackRuntime{
		compactionIndexRuntime: compactionIndexRuntime{
			runtimeWithContextLimits: runtimeWithContextLimits{fakeRuntime: &fakeRuntime{}, window: 200_000, output: 8_192},
			recorder:                 &compactionIndexRecorder{},
		},
	}
	service, sessionID := asyncCompactionFixture(t, "task-async-baseline", runtime)
	requestID := "task-async-baseline"

	for index := 0; index < rounds; index++ {
		// 每轮追加一段越线材料（首轮由夹具给出；后续轮覆盖兑换后的新窗口）。
		if index > 0 {
			appendFoldTriggeringRound(t, service, requestID, sessionID)
		}
		started := time.Now()
		service.components.context.MaybeScheduleAsyncCompaction(sessionID)
		waitForAsyncCondition(t, "baseline Phase A ready", 10*time.Second, func() bool {
			return runtime.readbackCount() >= index+1
		})
		swapped := false
		waitForAsyncCondition(t, "baseline swap", 10*time.Second, func() bool {
			swapped = service.components.context.BeginAsyncSwapIfReady(sessionID, requestID)
			return swapped
		})
		if !swapped {
			t.Fatalf("round %d: swap did not complete", index)
		}
		t.Logf("round %d: wall=%s", index, time.Since(started).Round(time.Millisecond))
	}

	stats := service.components.context.CompactionLatencyStats()
	if stats.Samples != rounds {
		t.Fatalf("Samples = %d, want %d（每轮兑换恰好落一条样本）", stats.Samples, rounds)
	}
	t.Logf("baseline: samples=%d p50=%dms p90=%dms p99=%dms",
		stats.Samples, stats.P50MS, stats.P90MS, stats.P99MS)
	if stats.P50MS < 0 || stats.P90MS < stats.P50MS || stats.P99MS < stats.P90MS {
		t.Fatalf("分位次序必须单调不减 p50≤p90≤p99: %+v", stats)
	}
	// 显式路径不进环的口径顺带钉住（环只接自动路径两打点）。
	if _, err := service.components.contextCompactionApplication.CompactContextNow(
		context.Background()); err == nil {
		if after := service.components.context.CompactionLatencyStats(); after.Samples != rounds {
			t.Fatalf("显式 /compact 不得进样本环: samples %d → %d", rounds, after.Samples)
		}
	}
}
