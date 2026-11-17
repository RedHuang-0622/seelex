package context_runtime

import (
	"math"
	"sort"
	"sync"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// latencyRingCapacity 是自动路径延迟样本的有界环容量：足够覆盖一次长会话的
// 压缩频次，又不会让 Stats 的排序代价无界增长。
const latencyRingCapacity = 128

// latencySample 是一次自动压缩兑换的分段耗时（毫秒）。分段口径（D11）：
// prepare = 触发 → Phase A 完成（判据 + 摘要）；swap_wait = Ready → Swapped
// （等兑换边界 + 兑换本身）；total = 触发 → 兑换完成。
type latencySample struct {
	prepareMS  int64
	swapWaitMS int64
	totalMS    int64
}

// latencyRecorder 是被动压缩（自动路径）的跨轮聚合计时器：有界样本环 +
// 分位读面。它刻意不与 CompactionGateTiming 合并——后者是**单轮瞬态**的门禁
// 分段（服务进度条，轮次结束即丢），本 recorder 是**跨轮聚合**的延迟分布
// （服务 runtime 指标与完成日志），两者生命周期与消费方都不同。
//
// 环只接自动路径（异步兑换 + 装配内兜底）：显式 /compact 是用户显式语义、
// 耗时形态不同，混进分布会污染 p99——打点侧保证（见状态机兑换成功路径）。
type latencyRecorder struct {
	mu      sync.Mutex
	samples []latencySample
}

// Record 追加一条样本；环满后滚动覆盖最旧的。
func (r *latencyRecorder) Record(prepareMS, swapWaitMS, totalMS int64) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.samples) >= latencyRingCapacity {
		copy(r.samples, r.samples[1:])
		r.samples[len(r.samples)-1] = latencySample{prepareMS, swapWaitMS, totalMS}
		return
	}
	r.samples = append(r.samples, latencySample{prepareMS, swapWaitMS, totalMS})
}

// Stats 返回 total 口径的 p50/p90/p99 与样本数（快照 wire 只暴露这一组；
// prepare / swap_wait 的分段耗时走完成日志，不进 wire）。
func (r *latencyRecorder) Stats() dto.CompactionLatencyStats {
	if r == nil {
		return dto.CompactionLatencyStats{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.samples) == 0 {
		return dto.CompactionLatencyStats{}
	}
	totals := make([]int64, 0, len(r.samples))
	for _, sample := range r.samples {
		totals = append(totals, sample.totalMS)
	}
	sort.Slice(totals, func(i, j int) bool { return totals[i] < totals[j] })
	return dto.CompactionLatencyStats{
		Samples: len(totals),
		P50MS:   percentileSorted(totals, 50),
		P90MS:   percentileSorted(totals, 90),
		P99MS:   percentileSorted(totals, 99),
	}
}

// percentileSorted 在升序样本上取最近邻百分位（index = ceil(p/100·n)−1）：
// 确定性口径，单样本时三个分位恒等于该样本，空样本返回 0。
func percentileSorted(sorted []int64, pct float64) int64 {
	if len(sorted) == 0 {
		return 0
	}
	index := int(math.Ceil(pct/100*float64(len(sorted)))) - 1
	if index < 0 {
		index = 0
	}
	if index >= len(sorted) {
		index = len(sorted) - 1
	}
	return sorted[index]
}
