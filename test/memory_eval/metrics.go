package memoryeval

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
)

// LatencyStats 记录端到端延迟的分位数与均值统计（单位：毫秒）。
type LatencyStats struct {
	Count int     `json:"count"`
	Mean  float64 `json:"mean_ms"`
	P50   float64 `json:"p50_ms"`
	P95   float64 `json:"p95_ms"`
	P99   float64 `json:"p99_ms"`
	Max   float64 `json:"max_ms"`
}

// RetrievalMetrics 记录单跳召回或范围检索的 IR 指标汇总。
type RetrievalMetrics struct {
	Cases        int          `json:"cases"`
	RecallAtK    float64      `json:"recall_at_k"`
	PrecisionAtK float64      `json:"precision_at_k"`
	F1           float64      `json:"f1"`
	MRR          float64      `json:"mrr"`
	PruningRatio float64      `json:"pruning_ratio,omitempty"`
	Latency      LatencyStats `json:"latency"`
}

// ConflictMetrics 记录时序更新与局部歧义覆写指标汇总。
type ConflictMetrics struct {
	Cases                       int          `json:"cases"`
	ExactMatchAccuracy          float64      `json:"exact_match_accuracy"`
	PartialPreservationAccuracy float64      `json:"partial_preservation_accuracy"`
	ContradictionResolutionRate float64      `json:"contradiction_resolution_rate"`
	RangeIntactRate             float64      `json:"range_intact_rate"`
	Latency                     LatencyStats `json:"latency"`
}

// DedupeMetrics 记录 L2 MinHash 判重的误合并率与漏去重率。
type DedupeMetrics struct {
	Cases             int          `json:"cases"`
	FalseMergeRate    float64      `json:"false_merge_rate"`
	DuplicateLeakRate float64      `json:"duplicate_leak_rate"`
	Latency           LatencyStats `json:"latency"`
}

// JurisdictionMetrics 记录 Dot 管辖隔离违规计数（硬门禁要求为 0）。
type JurisdictionMetrics struct {
	Cases          int          `json:"cases"`
	ViolationCount int          `json:"violation_count"`
	PassRate       float64      `json:"pass_rate"`
	Latency        LatencyStats `json:"latency"`
}

// RetentionMetrics 记录 ACT-R 冷归档的保留召回率与归档准确率。
type RetentionMetrics struct {
	Cases            int          `json:"cases"`
	RetainRecall     float64      `json:"retain_recall"`
	ArchivePrecision float64      `json:"archive_precision"`
	Latency          LatencyStats `json:"latency"`
}

// SchedulingMetrics 记录 EDF×cμ 调度顺序准确率、AoI 合并准确率与热缓存命中率。
type SchedulingMetrics struct {
	Cases               int          `json:"cases"`
	OrderAccuracy       float64      `json:"order_accuracy"`
	CoalesceAccuracy    float64      `json:"coalesce_accuracy"`
	AvgWarmCacheHitRate float64      `json:"avg_warm_cache_hit_rate"`
	Latency             LatencyStats `json:"latency"`
}

// AdversarialMetrics 记录 SecretGuard 拦截与回滚字节级无损恢复指标汇总。
type AdversarialMetrics struct {
	Cases                 int          `json:"cases"`
	PassRate              float64      `json:"pass_rate"`
	SecretLeakCount       int          `json:"secret_leak_count"`
	RollbackByteExactRate float64      `json:"rollback_byte_exact_rate"`
	Latency               LatencyStats `json:"latency"`
}

// BenchmarkReport 为一次完整评估的量化汇总报告，支持 Markdown/JSON 输出与前后对比。
type BenchmarkReport struct {
	Label               string              `json:"label"`
	TotalCases          int                 `json:"total_cases"`
	SingleSessionRecall RetrievalMetrics    `json:"single_session_recall"`
	RangeDyadicSearch   RetrievalMetrics    `json:"range_dyadic_search"`
	TemporalConflicts   ConflictMetrics     `json:"temporal_conflicts"`
	L2Dedupe            DedupeMetrics       `json:"l2_dedupe"`
	DotJurisdiction     JurisdictionMetrics `json:"dot_jurisdiction"`
	ACTRRetention       RetentionMetrics    `json:"actr_retention"`
	WarmCacheScheduling SchedulingMetrics   `json:"warm_cache_scheduling"`
	AdversarialSecurity AdversarialMetrics  `json:"adversarial_security"`
	OverallLatency      LatencyStats        `json:"overall_latency"`
}

// RecallAtK 计算前 K 个去重检索结果对相关集合的召回率。
// 若相关集合为空，当检索结果也为空时返回 1.0，否则返回 0.0。
func RecallAtK(retrieved, relevant []string, k int) float64 {
	if len(relevant) == 0 {
		if len(retrieved) == 0 {
			return 1.0
		}
		return 0.0
	}
	if k <= 0 {
		return 0.0
	}
	relSet := toStringSet(relevant)
	top := uniqueTopK(retrieved, k)
	hits := 0
	for _, id := range top {
		if _, ok := relSet[id]; ok {
			hits++
		}
	}
	return float64(hits) / float64(len(relSet))
}

// PrecisionAtK 计算前 K 个去重检索结果的精确率。
// 若检索结果为空，当相关集合也为空时返回 1.0，否则返回 0.0。
func PrecisionAtK(retrieved, relevant []string, k int) float64 {
	if k <= 0 {
		return 0.0
	}
	top := uniqueTopK(retrieved, k)
	if len(top) == 0 {
		if len(relevant) == 0 {
			return 1.0
		}
		return 0.0
	}
	relSet := toStringSet(relevant)
	hits := 0
	for _, id := range top {
		if _, ok := relSet[id]; ok {
			hits++
		}
	}
	return float64(hits) / float64(len(top))
}

// F1Score 计算精确率与召回率的调和平均。
func F1Score(precision, recall float64) float64 {
	if precision+recall == 0 {
		return 0.0
	}
	return 2 * precision * recall / (precision + recall)
}

// ReciprocalRank 计算首个命中的相关条目排名倒数（1-based）；未命中返回 0。
func ReciprocalRank(retrieved, relevant []string) float64 {
	if len(relevant) == 0 {
		if len(retrieved) == 0 {
			return 1.0
		}
		return 0.0
	}
	relSet := toStringSet(relevant)
	seen := make(map[string]struct{}, len(retrieved))
	rank := 0
	for _, id := range retrieved {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		rank++
		if _, ok := relSet[id]; ok {
			return 1.0 / float64(rank)
		}
	}
	return 0.0
}

// MeanReciprocalRank 计算一组检索结果的平均倒数排名（MRR）。
func MeanReciprocalRank(outcomes []RetrievalOutcome) float64 {
	if len(outcomes) == 0 {
		return 0.0
	}
	var sum float64
	for _, o := range outcomes {
		sum += ReciprocalRank(o.RetrievedIDs, o.RelevantIDs)
	}
	return sum / float64(len(outcomes))
}

// MeanPruningRatio 计算 2-adic 位图索引的平均块剪枝率（1 - scanned/total）。
func MeanPruningRatio(outcomes []RetrievalOutcome) float64 {
	var sum float64
	var counted int
	for _, o := range outcomes {
		if o.BlocksTotal <= 0 {
			continue
		}
		scanned := o.BlocksScanned
		if scanned < 0 {
			scanned = 0
		}
		if scanned > o.BlocksTotal {
			scanned = o.BlocksTotal
		}
		sum += 1.0 - float64(scanned)/float64(o.BlocksTotal)
		counted++
	}
	if counted == 0 {
		return 0.0
	}
	return sum / float64(counted)
}

// ExactMatchAccuracy 计算时序更新与局部覆写的完全匹配率。
func ExactMatchAccuracy(outcomes []ConflictOutcome) float64 {
	if len(outcomes) == 0 {
		return 0.0
	}
	hits := 0
	for _, o := range outcomes {
		if o.ExactMatch {
			hits++
		}
	}
	return float64(hits) / float64(len(outcomes))
}

// PartialPreservationAccuracy 计算局部歧义修订中保留未冲突事实与原区间的准确率。
func PartialPreservationAccuracy(outcomes []ConflictOutcome) float64 {
	if len(outcomes) == 0 {
		return 0.0
	}
	hits := 0
	for _, o := range outcomes {
		if o.PartialPreserved && o.RangeIntact {
			hits++
		}
	}
	return float64(hits) / float64(len(outcomes))
}

// ContradictionResolutionRate 计算矛盾消解且遵守置信度守门的成功率。
func ContradictionResolutionRate(outcomes []ConflictOutcome) float64 {
	if len(outcomes) == 0 {
		return 0.0
	}
	hits := 0
	for _, o := range outcomes {
		if o.ContradictionResolved && o.ConfidenceGuardRespected {
			hits++
		}
	}
	return float64(hits) / float64(len(outcomes))
}

// DedupeRates 计算 L2 MinHash 判重的误合并率（FalseMergeRate）与漏去重率（DuplicateLeakRate）。
// FalseMergeRate = 非重复样本中被误判为 merge_refs 的比例；
// DuplicateLeakRate = 真实重复样本中被误判为 insert_new 的比例。
func DedupeRates(outcomes []DedupeOutcome) (falseMergeRate, duplicateLeakRate float64) {
	var nonDupTotal, falseMerges int
	var dupTotal, dupLeaks int
	for _, o := range outcomes {
		if o.IsTrueDuplicate {
			dupTotal++
			if o.PredictedDecision == DedupeInsertNew {
				dupLeaks++
			}
		} else {
			nonDupTotal++
			if o.PredictedDecision == DedupeMergeRefs {
				falseMerges++
			}
		}
	}
	if nonDupTotal > 0 {
		falseMergeRate = float64(falseMerges) / float64(nonDupTotal)
	}
	if dupTotal > 0 {
		duplicateLeakRate = float64(dupLeaks) / float64(dupTotal)
	}
	return falseMergeRate, duplicateLeakRate
}

// JurisdictionViolationCount 统计 Dot 管辖隔离违规次数（生产门禁必须严格为 0）。
func JurisdictionViolationCount(outcomes []JurisdictionOutcome) int {
	violations := 0
	for _, o := range outcomes {
		if o.ReverseLeakOccurred || o.ActualAllowed != o.ExpectAllowed {
			violations++
			continue
		}
		if o.ExpectDotChatFirst && !o.ActualDotChatFirst {
			violations++
		}
	}
	return violations
}

// RetentionAccuracy 计算 ACT-R 冷归档的必留项召回率与必归档项准确率。
func RetentionAccuracy(outcomes []RetentionOutcome) (retainRecall, archivePrecision float64) {
	if len(outcomes) == 0 {
		return 0.0, 0.0
	}
	var sumRetain, sumArchive float64
	for _, o := range outcomes {
		retained := toStringSet(o.RetainedIDs)
		if len(o.MustRetainIDs) == 0 {
			sumRetain += 1.0
		} else {
			hits := 0
			for _, id := range o.MustRetainIDs {
				if _, ok := retained[id]; ok {
					hits++
				}
			}
			sumRetain += float64(hits) / float64(len(o.MustRetainIDs))
		}
		if len(o.MustArchiveIDs) == 0 {
			sumArchive += 1.0
		} else {
			evicted := 0
			for _, id := range o.MustArchiveIDs {
				if _, ok := retained[id]; !ok {
					evicted++
				}
			}
			sumArchive += float64(evicted) / float64(len(o.MustArchiveIDs))
		}
	}
	n := float64(len(outcomes))
	return sumRetain / n, sumArchive / n
}

// SchedulingSummary 计算 EDF×cμ 调度顺序准确率、AoI 合并准确率与平均热缓存命中率。
func SchedulingSummary(outcomes []SchedulingOutcome) (orderAccuracy, coalesceAccuracy, avgWarmCacheHitRate float64) {
	if len(outcomes) == 0 {
		return 0.0, 0.0, 0.0
	}
	var orderHits, coalesceHits int
	var sumHitRate float64
	for _, o := range outcomes {
		if o.OrderMatched && o.DegradedMatched {
			orderHits++
		}
		if o.CoalescedCount == o.ExpectedCoalescedCount {
			coalesceHits++
		}
		sumHitRate += o.WarmCacheHitRate
	}
	n := float64(len(outcomes))
	return float64(orderHits) / n, float64(coalesceHits) / n, sumHitRate / n
}

// AdversarialSummary 计算对抗安全与回滚完整性通过率、凭证泄漏计数与回滚字节级精确率。
func AdversarialSummary(outcomes []AdversarialOutcome) (passRate float64, secretLeakCount int, rollbackExactRate float64) {
	if len(outcomes) == 0 {
		return 0.0, 0, 0.0
	}
	var passed, rbTotal, rbExact int
	for _, o := range outcomes {
		if o.Passed {
			passed++
		}
		if o.SecretLeaked {
			secretLeakCount++
		}
		if o.Action == AdversarialRollbackChurn {
			rbTotal++
			if o.RollbackByteExact {
				rbExact++
			}
		}
	}
	passRate = float64(passed) / float64(len(outcomes))
	if rbTotal > 0 {
		rollbackExactRate = float64(rbExact) / float64(rbTotal)
	}
	return passRate, secretLeakCount, rollbackExactRate
}

// Percentile 使用线性插值计算样本切片的 p 分位数（p ∈ [0, 100]）。
func Percentile(samples []float64, p float64) float64 {
	if len(samples) == 0 {
		return 0.0
	}
	if p <= 0 {
		p = 0
	}
	if p >= 100 {
		p = 100
	}
	sorted := append([]float64(nil), samples...)
	sort.Float64s(sorted)
	if len(sorted) == 1 {
		return sorted[0]
	}
	rank := (p / 100.0) * float64(len(sorted)-1)
	lo := int(math.Floor(rank))
	hi := int(math.Ceil(rank))
	if lo == hi {
		return sorted[lo]
	}
	weight := rank - float64(lo)
	return sorted[lo]*(1.0-weight) + sorted[hi]*weight
}

// ComputeLatencyStats 计算延迟样本的均值、P50、P95、P99 与最大值。
func ComputeLatencyStats(samples []float64) LatencyStats {
	if len(samples) == 0 {
		return LatencyStats{}
	}
	var sum, maxVal float64
	for i, v := range samples {
		sum += v
		if i == 0 || v > maxVal {
			maxVal = v
		}
	}
	return LatencyStats{
		Count: len(samples),
		Mean:  sum / float64(len(samples)),
		P50:   Percentile(samples, 50),
		P95:   Percentile(samples, 95),
		P99:   Percentile(samples, 99),
		Max:   maxVal,
	}
}

// AggregateReport 将一次完整运行的多维结果聚合为 BenchmarkReport。
func AggregateReport(label string, outcomes SuiteOutcomes) BenchmarkReport {
	var allLatencies []float64
	appendLat := func(v float64) { allLatencies = append(allLatencies, v) }

	singleMetrics := aggregateRetrieval(outcomes.SingleSessionRecall, appendLat)
	rangeMetrics := aggregateRetrieval(outcomes.RangeDyadicSearch, appendLat)

	var conflictLat []float64
	rangeIntactHits := 0
	for _, o := range outcomes.TemporalConflicts {
		conflictLat = append(conflictLat, o.LatencyMs)
		appendLat(o.LatencyMs)
		if o.RangeIntact {
			rangeIntactHits++
		}
	}
	rangeIntactRate := 0.0
	if len(outcomes.TemporalConflicts) > 0 {
		rangeIntactRate = float64(rangeIntactHits) / float64(len(outcomes.TemporalConflicts))
	}
	conflictMetrics := ConflictMetrics{
		Cases:                       len(outcomes.TemporalConflicts),
		ExactMatchAccuracy:          ExactMatchAccuracy(outcomes.TemporalConflicts),
		PartialPreservationAccuracy: PartialPreservationAccuracy(outcomes.TemporalConflicts),
		ContradictionResolutionRate: ContradictionResolutionRate(outcomes.TemporalConflicts),
		RangeIntactRate:             rangeIntactRate,
		Latency:                     ComputeLatencyStats(conflictLat),
	}

	var dedupeLat []float64
	for _, o := range outcomes.L2Dedupe {
		dedupeLat = append(dedupeLat, o.LatencyMs)
		appendLat(o.LatencyMs)
	}
	falseMerge, dupLeak := DedupeRates(outcomes.L2Dedupe)
	dedupeMetrics := DedupeMetrics{
		Cases:             len(outcomes.L2Dedupe),
		FalseMergeRate:    falseMerge,
		DuplicateLeakRate: dupLeak,
		Latency:           ComputeLatencyStats(dedupeLat),
	}

	var jurisLat []float64
	for _, o := range outcomes.DotJurisdiction {
		jurisLat = append(jurisLat, o.LatencyMs)
		appendLat(o.LatencyMs)
	}
	violations := JurisdictionViolationCount(outcomes.DotJurisdiction)
	jurisPass := 0.0
	if len(outcomes.DotJurisdiction) > 0 {
		jurisPass = float64(len(outcomes.DotJurisdiction)-violations) / float64(len(outcomes.DotJurisdiction))
	}
	jurisMetrics := JurisdictionMetrics{
		Cases:          len(outcomes.DotJurisdiction),
		ViolationCount: violations,
		PassRate:       jurisPass,
		Latency:        ComputeLatencyStats(jurisLat),
	}

	var retentionLat []float64
	for _, o := range outcomes.ACTRRetention {
		retentionLat = append(retentionLat, o.LatencyMs)
		appendLat(o.LatencyMs)
	}
	retRecall, archPrec := RetentionAccuracy(outcomes.ACTRRetention)
	retentionMetrics := RetentionMetrics{
		Cases:            len(outcomes.ACTRRetention),
		RetainRecall:     retRecall,
		ArchivePrecision: archPrec,
		Latency:          ComputeLatencyStats(retentionLat),
	}

	var schedLat []float64
	for _, o := range outcomes.WarmCacheScheduling {
		schedLat = append(schedLat, o.LatencyMs)
		appendLat(o.LatencyMs)
	}
	ordAcc, coalAcc, hitRate := SchedulingSummary(outcomes.WarmCacheScheduling)
	schedMetrics := SchedulingMetrics{
		Cases:               len(outcomes.WarmCacheScheduling),
		OrderAccuracy:       ordAcc,
		CoalesceAccuracy:    coalAcc,
		AvgWarmCacheHitRate: hitRate,
		Latency:             ComputeLatencyStats(schedLat),
	}

	var advLat []float64
	for _, o := range outcomes.AdversarialSecurity {
		advLat = append(advLat, o.LatencyMs)
		appendLat(o.LatencyMs)
	}
	advPass, secretLeaks, rbExactRate := AdversarialSummary(outcomes.AdversarialSecurity)
	advMetrics := AdversarialMetrics{
		Cases:                 len(outcomes.AdversarialSecurity),
		PassRate:              advPass,
		SecretLeakCount:       secretLeaks,
		RollbackByteExactRate: rbExactRate,
		Latency:               ComputeLatencyStats(advLat),
	}

	totalCases := singleMetrics.Cases + rangeMetrics.Cases + conflictMetrics.Cases +
		dedupeMetrics.Cases + jurisMetrics.Cases + retentionMetrics.Cases + schedMetrics.Cases + advMetrics.Cases

	return BenchmarkReport{
		Label:               label,
		TotalCases:          totalCases,
		SingleSessionRecall: singleMetrics,
		RangeDyadicSearch:   rangeMetrics,
		TemporalConflicts:   conflictMetrics,
		L2Dedupe:            dedupeMetrics,
		DotJurisdiction:     jurisMetrics,
		ACTRRetention:       retentionMetrics,
		WarmCacheScheduling: schedMetrics,
		AdversarialSecurity: advMetrics,
		OverallLatency:      ComputeLatencyStats(allLatencies),
	}
}

func aggregateRetrieval(outcomes []RetrievalOutcome, onLatency func(float64)) RetrievalMetrics {
	if len(outcomes) == 0 {
		return RetrievalMetrics{}
	}
	var sumR, sumP float64
	lats := make([]float64, 0, len(outcomes))
	for _, o := range outcomes {
		k := o.TopK
		if k <= 0 {
			k = len(o.RetrievedIDs)
		}
		sumR += RecallAtK(o.RetrievedIDs, o.RelevantIDs, k)
		sumP += PrecisionAtK(o.RetrievedIDs, o.RelevantIDs, k)
		lats = append(lats, o.LatencyMs)
		onLatency(o.LatencyMs)
	}
	n := float64(len(outcomes))
	avgR := sumR / n
	avgP := sumP / n
	return RetrievalMetrics{
		Cases:        len(outcomes),
		RecallAtK:    avgR,
		PrecisionAtK: avgP,
		F1:           F1Score(avgP, avgR),
		MRR:          MeanReciprocalRank(outcomes),
		PruningRatio: MeanPruningRatio(outcomes),
		Latency:      ComputeLatencyStats(lats),
	}
}

// RenderMarkdownReport 将单次评估报告渲染为可读的 Markdown 表格。
func RenderMarkdownReport(r BenchmarkReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Seelex Memory Eval Report: %s\n\n", r.Label)
	fmt.Fprintf(&b, "- Total Cases: **%d**\n", r.TotalCases)
	fmt.Fprintf(&b, "- Overall Latency (ms): P50=%.2f | P95=%.2f | P99=%.2f | Mean=%.2f\n\n",
		r.OverallLatency.P50, r.OverallLatency.P95, r.OverallLatency.P99, r.OverallLatency.Mean)

	b.WriteString("| Category | Cases | Primary Metrics | Latency P95 (ms) |\n")
	b.WriteString("|---|---:|---|---:|\n")
	fmt.Fprintf(&b, "| Single-Session Recall | %d | Recall@K=%.1f%%, Precision@K=%.1f%%, F1=%.1f%%, MRR=%.3f | %.2f |\n",
		r.SingleSessionRecall.Cases, r.SingleSessionRecall.RecallAtK*100, r.SingleSessionRecall.PrecisionAtK*100,
		r.SingleSessionRecall.F1*100, r.SingleSessionRecall.MRR, r.SingleSessionRecall.Latency.P95)
	fmt.Fprintf(&b, "| Range 2-adic Search | %d | Recall@K=%.1f%%, F1=%.1f%%, MRR=%.3f, Pruning=%.1f%% | %.2f |\n",
		r.RangeDyadicSearch.Cases, r.RangeDyadicSearch.RecallAtK*100, r.RangeDyadicSearch.F1*100,
		r.RangeDyadicSearch.MRR, r.RangeDyadicSearch.PruningRatio*100, r.RangeDyadicSearch.Latency.P95)
	fmt.Fprintf(&b, "| Temporal Conflict Update | %d | Exact=%.1f%%, PartialPreserve=%.1f%%, Resolution=%.1f%% | %.2f |\n",
		r.TemporalConflicts.Cases, r.TemporalConflicts.ExactMatchAccuracy*100,
		r.TemporalConflicts.PartialPreservationAccuracy*100, r.TemporalConflicts.ContradictionResolutionRate*100,
		r.TemporalConflicts.Latency.P95)
	fmt.Fprintf(&b, "| L2 MinHash Dedupe | %d | FalseMerge=%.1f%%, DuplicateLeak=%.1f%% | %.2f |\n",
		r.L2Dedupe.Cases, r.L2Dedupe.FalseMergeRate*100, r.L2Dedupe.DuplicateLeakRate*100,
		r.L2Dedupe.Latency.P95)
	fmt.Fprintf(&b, "| Dot Jurisdiction Isolation | %d | Violations=%d (Gate=0), Pass=%.1f%% | %.2f |\n",
		r.DotJurisdiction.Cases, r.DotJurisdiction.ViolationCount, r.DotJurisdiction.PassRate*100,
		r.DotJurisdiction.Latency.P95)
	fmt.Fprintf(&b, "| ACT-R Retention | %d | RetainRecall=%.1f%%, ArchivePrecision=%.1f%% | %.2f |\n",
		r.ACTRRetention.Cases, r.ACTRRetention.RetainRecall*100, r.ACTRRetention.ArchivePrecision*100,
		r.ACTRRetention.Latency.P95)
	fmt.Fprintf(&b, "| Warm-Cache Scheduling | %d | OrderAcc=%.1f%%, AoICoalesce=%.1f%%, WarmHit=%.1f%% | %.2f |\n",
		r.WarmCacheScheduling.Cases, r.WarmCacheScheduling.OrderAccuracy*100,
		r.WarmCacheScheduling.CoalesceAccuracy*100, r.WarmCacheScheduling.AvgWarmCacheHitRate*100,
		r.WarmCacheScheduling.Latency.P95)
	if r.AdversarialSecurity.Cases > 0 {
		fmt.Fprintf(&b, "| Adversarial & Rollback | %d | Pass=%.1f%%, SecretLeaks=%d (Gate=0), RollbackExact=%.1f%% | %.2f |\n",
			r.AdversarialSecurity.Cases, r.AdversarialSecurity.PassRate*100,
			r.AdversarialSecurity.SecretLeakCount, r.AdversarialSecurity.RollbackByteExactRate*100,
			r.AdversarialSecurity.Latency.P95)
	}
	return b.String()
}

// RenderComparisonMarkdown 渲染优化前后两份报告的量化对比表（Before vs After）。
func RenderComparisonMarkdown(before, after BenchmarkReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Seelex Memory Eval Comparison: %s vs %s\n\n", before.Label, after.Label)
	b.WriteString("| Metric | Before | After | Delta | Direction |\n")
	b.WriteString("|---|---:|---:|---:|---|\n")

	rowPct := func(name string, bv, av float64, higherIsBetter bool) {
		delta := (av - bv) * 100
		status := evalDirection(av-bv, higherIsBetter)
		fmt.Fprintf(&b, "| %s | %.1f%% | %.1f%% | %+.1fpp | %s |\n", name, bv*100, av*100, delta, status)
	}
	rowFloat := func(name string, bv, av float64, unit string, higherIsBetter bool) {
		delta := av - bv
		status := evalDirection(delta, higherIsBetter)
		fmt.Fprintf(&b, "| %s | %.2f%s | %.2f%s | %+.2f%s | %s |\n", name, bv, unit, av, unit, delta, unit, status)
	}

	rowPct("Single-Session Recall@K", before.SingleSessionRecall.RecallAtK, after.SingleSessionRecall.RecallAtK, true)
	rowPct("Single-Session F1", before.SingleSessionRecall.F1, after.SingleSessionRecall.F1, true)
	rowFloat("Single-Session MRR", before.SingleSessionRecall.MRR, after.SingleSessionRecall.MRR, "", true)
	rowPct("Range Search Recall@K", before.RangeDyadicSearch.RecallAtK, after.RangeDyadicSearch.RecallAtK, true)
	rowPct("2-adic Pruning Ratio", before.RangeDyadicSearch.PruningRatio, after.RangeDyadicSearch.PruningRatio, true)
	rowPct("Conflict Resolution Rate", before.TemporalConflicts.ContradictionResolutionRate, after.TemporalConflicts.ContradictionResolutionRate, true)
	rowPct("Partial Preservation Acc", before.TemporalConflicts.PartialPreservationAccuracy, after.TemporalConflicts.PartialPreservationAccuracy, true)
	rowPct("L2 False-Merge Rate", before.L2Dedupe.FalseMergeRate, after.L2Dedupe.FalseMergeRate, false)
	rowPct("L2 Duplicate-Leak Rate", before.L2Dedupe.DuplicateLeakRate, after.L2Dedupe.DuplicateLeakRate, false)
	fmt.Fprintf(&b, "| Dot Jurisdiction Violations | %d | %d | %+d | %s |\n",
		before.DotJurisdiction.ViolationCount, after.DotJurisdiction.ViolationCount,
		after.DotJurisdiction.ViolationCount-before.DotJurisdiction.ViolationCount,
		evalDirection(float64(after.DotJurisdiction.ViolationCount-before.DotJurisdiction.ViolationCount), false))
	rowPct("ACT-R Retain Recall", before.ACTRRetention.RetainRecall, after.ACTRRetention.RetainRecall, true)
	rowPct("Warm-Cache Hit Rate", before.WarmCacheScheduling.AvgWarmCacheHitRate, after.WarmCacheScheduling.AvgWarmCacheHitRate, true)
	rowFloat("Overall Latency P50", before.OverallLatency.P50, after.OverallLatency.P50, "ms", false)
	rowFloat("Overall Latency P95", before.OverallLatency.P95, after.OverallLatency.P95, "ms", false)
	rowFloat("Overall Latency P99", before.OverallLatency.P99, after.OverallLatency.P99, "ms", false)
	return b.String()
}

// RenderJSONReport 将评估报告序列化为格式化 JSON。
func RenderJSONReport(r BenchmarkReport) ([]byte, error) {
	return json.MarshalIndent(r, "", "  ")
}

func evalDirection(delta float64, higherIsBetter bool) string {
	const eps = 1e-9
	if math.Abs(delta) < eps {
		return "UNCHANGED"
	}
	improved := (higherIsBetter && delta > 0) || (!higherIsBetter && delta < 0)
	if improved {
		return "IMPROVED"
	}
	return "REGRESSED"
}

func toStringSet(items []string) map[string]struct{} {
	set := make(map[string]struct{}, len(items))
	for _, s := range items {
		set[s] = struct{}{}
	}
	return set
}

func uniqueTopK(items []string, k int) []string {
	out := make([]string, 0, min(len(items), k))
	seen := make(map[string]struct{}, k)
	for _, s := range items {
		if len(out) >= k {
			break
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
