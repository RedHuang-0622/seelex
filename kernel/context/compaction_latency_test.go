package context_runtime

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestPercentileSortedBoundaries(t *testing.T) {
	cases := []struct {
		name   string
		sorted []int64
		pct    float64
		want   int64
	}{
		{"empty", nil, 50, 0},
		{"single", []int64{42}, 50, 42},
		{"single p99", []int64{42}, 99, 42},
		{"hundred p50", seq(1, 100), 50, 50},
		{"hundred p90", seq(1, 100), 90, 90},
		{"hundred p99", seq(1, 100), 99, 99},
		{"two p50", []int64{10, 20}, 50, 10},
		{"two p99", []int64{10, 20}, 99, 20},
		{"three p90", []int64{1, 2, 3}, 90, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := percentileSorted(tc.sorted, tc.pct); got != tc.want {
				t.Fatalf("percentileSorted(%v, %v) = %d, want %d", tc.sorted, tc.pct, got, tc.want)
			}
		})
	}
}

func seq(from, to int) []int64 {
	out := make([]int64, 0, to-from+1)
	for v := from; v <= to; v++ {
		out = append(out, int64(v))
	}
	return out
}

func TestLatencyRecorderStatsEmpty(t *testing.T) {
	var recorder latencyRecorder
	stats := recorder.Stats()
	if stats.Samples != 0 || stats.P50MS != 0 || stats.P90MS != 0 || stats.P99MS != 0 {
		t.Fatalf("empty recorder stats = %+v, want zeroed dto.CompactionLatencyStats", stats)
	}
	if stats != (dto.CompactionLatencyStats{}) {
		t.Fatalf("empty recorder stats should equal zero dto value, got %+v", stats)
	}
}

func TestLatencyRecorderSingleSample(t *testing.T) {
	var recorder latencyRecorder
	recorder.Record(120, 5, 300)
	stats := recorder.Stats()
	if stats.Samples != 1 || stats.P50MS != 300 || stats.P90MS != 300 || stats.P99MS != 300 {
		t.Fatalf("single sample stats = %+v, want Samples=1 with all percentiles=300 (total 口径)", stats)
	}
}

func TestLatencyRecorderBoundedRing(t *testing.T) {
	var recorder latencyRecorder
	// 灌 130 条（环容量 128）：最旧两条被挤出，分位数只由最后 128 条决定。
	for v := 1; v <= 130; v++ {
		recorder.Record(0, 0, int64(v))
	}
	stats := recorder.Stats()
	if stats.Samples != latencyRingCapacity {
		t.Fatalf("ring samples = %d, want %d (有界环容量)", stats.Samples, latencyRingCapacity)
	}
	// 最后 128 条 = 3..130；p50 最近邻 = ceil(0.5*128)-1 = 63 → 第 64 小 = 66
	if stats.P50MS != 66 {
		t.Fatalf("ring p50 = %d, want 66 (样本 3..130 的中位)", stats.P50MS)
	}
	// p99：ceil(0.99*128)-1 = 126 → 第 127 小 = 129
	if stats.P99MS != 129 {
		t.Fatalf("ring p99 = %d, want 129", stats.P99MS)
	}
}

func TestLatencyRecorderPercentileMath(t *testing.T) {
	var recorder latencyRecorder
	for _, v := range []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10} {
		recorder.Record(0, 0, v)
	}
	stats := recorder.Stats()
	// p50 = 第 5 小 = 5；p90 = 第 9 小 = 9；p99 = 第 10 小 = 10
	if stats.P50MS != 5 || stats.P90MS != 9 || stats.P99MS != 10 {
		t.Fatalf("stats = %+v, want p50=5 p90=9 p99=10", stats)
	}
}
