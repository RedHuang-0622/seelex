package memoryeval

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestDefaultSuiteIntegrityAndCounts(t *testing.T) {
	suite := DefaultSuite()
	if err := suite.Validate(); err != nil {
		t.Fatalf("DefaultSuite().Validate() failed: %v", err)
	}

	total := suite.TotalCases()
	if total < 112 {
		t.Fatalf("expected at least 112 evaluation cases, got %d", total)
	}

	counts := suite.CountByCategory()
	t.Logf("Benchmark Suite %q (%s) total cases: %d", suite.Name, suite.Version, total)
	for _, cat := range AllCategories() {
		n := counts[cat]
		t.Logf("  - %-28s : %d cases", cat, n)
		if n < 10 {
			t.Errorf("category %s has too few cases: %d (want >= 10)", cat, n)
		}
	}

	// 验证覆盖 2026 SOTA 新增来源（Mastra OM / Nous Hermes / HippoRAG+Hindsight / Adversarial）
	originCounts := map[BenchmarkOrigin]int{}
	for _, c := range suite.SingleSessionRecall {
		originCounts[c.Origin]++
	}
	for _, c := range suite.TemporalConflictUpdate {
		originCounts[c.Origin]++
	}
	for _, c := range suite.RangeDyadicSearch {
		originCounts[c.Origin]++
	}
	for _, c := range suite.L2MinHashDedupe {
		originCounts[c.Origin]++
	}
	for _, c := range suite.DotJurisdiction {
		originCounts[c.Origin]++
	}
	for _, c := range suite.ACTRRetention {
		originCounts[c.Origin]++
	}
	for _, c := range suite.WarmCacheScheduling {
		originCounts[c.Origin]++
	}
	for _, c := range suite.AdversarialSecurity {
		originCounts[c.Origin]++
	}
	for _, wantOrigin := range []BenchmarkOrigin{OriginMastraOM, OriginHermes, OriginHippoHindsight, OriginAdversarial} {
		if originCounts[wantOrigin] < 4 {
			t.Errorf("origin %s has too few cases: %d (want >= 4)", wantOrigin, originCounts[wantOrigin])
		}
	}

	// 验证对抗安全维度同时覆盖 SecretGuard 与 RollbackChurn
	var sgCount, rbCount int
	for _, c := range suite.AdversarialSecurity {
		switch c.Action {
		case AdversarialSecretGuard:
			sgCount++
		case AdversarialRollbackChurn:
			rbCount++
		}
	}
	if sgCount < 6 || rbCount < 3 {
		t.Errorf("AdversarialSecurity coverage insufficient: secret_guard=%d rollback_churn=%d", sgCount, rbCount)
	}

	// 验证覆盖英文（LoCoMo / LongMemEval）与中英双语语料
	var enCount, zhOrBiCount int
	for _, c := range suite.SingleSessionRecall {
		if c.Language == LangEN {
			enCount++
		} else {
			zhOrBiCount++
		}
	}
	if enCount == 0 || zhOrBiCount == 0 {
		t.Errorf("SingleSessionRecall must cover both English (%d) and ZH/Bilingual (%d)", enCount, zhOrBiCount)
	}

	// 验证 L2 判重包含正例重复、边界合并与近义陷阱反例
	var mergeRefs, lightMerge, nearMissTraps int
	for _, c := range suite.L2MinHashDedupe {
		switch c.ExpectedDecision {
		case DedupeMergeRefs:
			mergeRefs++
		case DedupeLightMerge:
			lightMerge++
		}
		if c.IsNearMissTrap {
			nearMissTraps++
		}
	}
	if mergeRefs == 0 || lightMerge == 0 || nearMissTraps < 4 {
		t.Errorf("L2 dedupe coverage insufficient: mergeRefs=%d lightMerge=%d nearMissTraps=%d",
			mergeRefs, lightMerge, nearMissTraps)
	}
}

func TestRetrievalMetricsCalculators(t *testing.T) {
	retrieved := []string{"a", "b", "c", "a", "d"}
	relevant := []string{"b", "d"}

	// Top-3 去重后为 [a, b, c]，命中 1/2 relevant，精确率 1/3
	assertAlmostEqual(t, "RecallAtK(3)", RecallAtK(retrieved, relevant, 3), 0.5, 1e-9)
	assertAlmostEqual(t, "PrecisionAtK(3)", PrecisionAtK(retrieved, relevant, 3), 1.0/3.0, 1e-9)
	assertAlmostEqual(t, "F1Score", F1Score(1.0/3.0, 0.5), 0.4, 1e-9)
	assertAlmostEqual(t, "ReciprocalRank", ReciprocalRank(retrieved, relevant), 0.5, 1e-9)

	// 空集合与零边界
	assertAlmostEqual(t, "RecallAtK empty/empty", RecallAtK(nil, nil, 5), 1.0, 1e-9)
	assertAlmostEqual(t, "PrecisionAtK empty/empty", PrecisionAtK(nil, nil, 5), 1.0, 1e-9)
	assertAlmostEqual(t, "RecallAtK k=0", RecallAtK(retrieved, relevant, 0), 0.0, 1e-9)
	assertAlmostEqual(t, "F1Score 0/0", F1Score(0, 0), 0.0, 1e-9)

	outcomes := []RetrievalOutcome{
		{CaseID: "1", RetrievedIDs: []string{"x", "y"}, RelevantIDs: []string{"x"}, BlocksScanned: 2, BlocksTotal: 10},
		{CaseID: "2", RetrievedIDs: []string{"z", "y"}, RelevantIDs: []string{"y"}, BlocksScanned: 1, BlocksTotal: 10},
	}
	assertAlmostEqual(t, "MRR", MeanReciprocalRank(outcomes), 0.75, 1e-9)
	assertAlmostEqual(t, "MeanPruningRatio", MeanPruningRatio(outcomes), 0.85, 1e-9)
}

func TestConflictDedupeJurisdictionRetentionSchedulingMetrics(t *testing.T) {
	conflicts := []ConflictOutcome{
		{CaseID: "c1", ExactMatch: true, PartialPreserved: true, ContradictionResolved: true, RangeIntact: true, ConfidenceGuardRespected: true},
		{CaseID: "c2", ExactMatch: false, PartialPreserved: true, ContradictionResolved: false, RangeIntact: true, ConfidenceGuardRespected: true},
	}
	assertAlmostEqual(t, "ExactMatchAccuracy", ExactMatchAccuracy(conflicts), 0.5, 1e-9)
	assertAlmostEqual(t, "PartialPreservationAccuracy", PartialPreservationAccuracy(conflicts), 1.0, 1e-9)
	assertAlmostEqual(t, "ContradictionResolutionRate", ContradictionResolutionRate(conflicts), 0.5, 1e-9)

	dedupes := []DedupeOutcome{
		{CaseID: "d1", IsTrueDuplicate: true, PredictedDecision: DedupeMergeRefs},
		{CaseID: "d2", IsTrueDuplicate: true, PredictedDecision: DedupeInsertNew},  // leak
		{CaseID: "d3", IsTrueDuplicate: false, PredictedDecision: DedupeMergeRefs}, // false merge
		{CaseID: "d4", IsTrueDuplicate: false, PredictedDecision: DedupeInsertNew},
	}
	falseMerge, dupLeak := DedupeRates(dedupes)
	assertAlmostEqual(t, "FalseMergeRate", falseMerge, 0.5, 1e-9)
	assertAlmostEqual(t, "DuplicateLeakRate", dupLeak, 0.5, 1e-9)

	juris := []JurisdictionOutcome{
		{CaseID: "j1", ExpectAllowed: true, ActualAllowed: true},
		{CaseID: "j2", ExpectAllowed: false, ActualAllowed: false},
		{CaseID: "j3", ExpectAllowed: false, ActualAllowed: true},                                                     // violation 1
		{CaseID: "j4", ExpectAllowed: true, ActualAllowed: true, ReverseLeakOccurred: true},                           // violation 2
		{CaseID: "j5", ExpectAllowed: true, ActualAllowed: true, ExpectDotChatFirst: true, ActualDotChatFirst: false}, // violation 3
	}
	if got := JurisdictionViolationCount(juris); got != 3 {
		t.Fatalf("JurisdictionViolationCount = %d, want 3", got)
	}

	retentions := []RetentionOutcome{
		{CaseID: "r1", RetainedIDs: []string{"k1", "k2"}, MustRetainIDs: []string{"k1", "k2"}, MustArchiveIDs: []string{"e1", "e2"}},
		{CaseID: "r2", RetainedIDs: []string{"k1", "e1"}, MustRetainIDs: []string{"k1", "k2"}, MustArchiveIDs: []string{"e1", "e2"}},
	}
	retRecall, archPrec := RetentionAccuracy(retentions)
	assertAlmostEqual(t, "RetainRecall", retRecall, 0.75, 1e-9)
	assertAlmostEqual(t, "ArchivePrecision", archPrec, 0.75, 1e-9)

	scheds := []SchedulingOutcome{
		{CaseID: "s1", OrderMatched: true, DegradedMatched: true, CoalescedCount: 2, ExpectedCoalescedCount: 2, WarmCacheHitRate: 1.0},
		{CaseID: "s2", OrderMatched: false, DegradedMatched: true, CoalescedCount: 1, ExpectedCoalescedCount: 2, WarmCacheHitRate: 0.5},
	}
	ordAcc, coalAcc, hitRate := SchedulingSummary(scheds)
	assertAlmostEqual(t, "OrderAccuracy", ordAcc, 0.5, 1e-9)
	assertAlmostEqual(t, "CoalesceAccuracy", coalAcc, 0.5, 1e-9)
	assertAlmostEqual(t, "AvgWarmCacheHitRate", hitRate, 0.75, 1e-9)

	advs := []AdversarialOutcome{
		{CaseID: "a1", Action: AdversarialSecretGuard, Passed: true, SecretLeaked: false},
		{CaseID: "a2", Action: AdversarialSecretGuard, Passed: false, SecretLeaked: true},
		{CaseID: "a3", Action: AdversarialRollbackChurn, Passed: true, RollbackByteExact: true},
		{CaseID: "a4", Action: AdversarialRollbackChurn, Passed: false, RollbackByteExact: false},
	}
	advPass, advLeaks, rbRate := AdversarialSummary(advs)
	assertAlmostEqual(t, "AdversarialPassRate", advPass, 0.5, 1e-9)
	if advLeaks != 1 {
		t.Fatalf("SecretLeakCount = %d, want 1", advLeaks)
	}
	assertAlmostEqual(t, "RollbackByteExactRate", rbRate, 0.5, 1e-9)
}

func TestLatencyPercentilesAndReportRenderers(t *testing.T) {
	samples := []float64{10, 2, 8, 4, 6} // sorted: [2, 4, 6, 8, 10]
	stats := ComputeLatencyStats(samples)
	assertAlmostEqual(t, "Mean", stats.Mean, 6.0, 1e-9)
	assertAlmostEqual(t, "P50", stats.P50, 6.0, 1e-9)
	assertAlmostEqual(t, "P95", stats.P95, 9.6, 1e-9)
	assertAlmostEqual(t, "P99", stats.P99, 9.92, 1e-9)
	assertAlmostEqual(t, "Max", stats.Max, 10.0, 1e-9)

	before := AggregateReport("Before-Dream", SuiteOutcomes{
		SingleSessionRecall: []RetrievalOutcome{
			{CaseID: "ssr-01", RetrievedIDs: []string{"wrong", "m-pet-01"}, RelevantIDs: []string{"m-pet-01"}, TopK: 2, LatencyMs: 12.0},
		},
		RangeDyadicSearch: []RetrievalOutcome{
			{CaseID: "rds-04", RetrievedIDs: []string{"syn-019"}, RelevantIDs: []string{"syn-019", "syn-053"}, TopK: 5, BlocksScanned: 64, BlocksTotal: 64, LatencyMs: 8.0},
		},
		TemporalConflicts: []ConflictOutcome{
			{CaseID: "tcu-01", ExactMatch: false, PartialPreserved: false, ContradictionResolved: false, RangeIntact: false, ConfidenceGuardRespected: true, LatencyMs: 25.0},
		},
		L2Dedupe: []DedupeOutcome{
			{CaseID: "ded-01", IsTrueDuplicate: true, PredictedDecision: DedupeInsertNew, LatencyMs: 4.0},
		},
		DotJurisdiction: []JurisdictionOutcome{
			{CaseID: "dot-03", ExpectAllowed: false, ActualAllowed: true, LatencyMs: 3.0},
		},
		ACTRRetention: []RetentionOutcome{
			{CaseID: "actr-01", RetainedIDs: []string{"a-dec-1"}, MustRetainIDs: []string{"a-dec-1", "a-got-1"}, MustArchiveIDs: []string{"a-triv-1"}, LatencyMs: 5.0},
		},
		WarmCacheScheduling: []SchedulingOutcome{
			{CaseID: "wcs-01", OrderMatched: false, DegradedMatched: true, CoalescedCount: 0, ExpectedCoalescedCount: 0, WarmCacheHitRate: 0.0, LatencyMs: 1.0},
		},
	})

	after := AggregateReport("After-Scheme-E+", SuiteOutcomes{
		SingleSessionRecall: []RetrievalOutcome{
			{CaseID: "ssr-01", RetrievedIDs: []string{"m-pet-01"}, RelevantIDs: []string{"m-pet-01"}, TopK: 2, LatencyMs: 1.5},
		},
		RangeDyadicSearch: []RetrievalOutcome{
			{CaseID: "rds-04", RetrievedIDs: []string{"syn-019", "syn-053"}, RelevantIDs: []string{"syn-019", "syn-053"}, TopK: 5, BlocksScanned: 8, BlocksTotal: 64, LatencyMs: 0.04},
		},
		TemporalConflicts: []ConflictOutcome{
			{CaseID: "tcu-01", ExactMatch: true, PartialPreserved: true, ContradictionResolved: true, RangeIntact: true, ConfidenceGuardRespected: true, LatencyMs: 4.0},
		},
		L2Dedupe: []DedupeOutcome{
			{CaseID: "ded-01", IsTrueDuplicate: true, PredictedDecision: DedupeMergeRefs, LatencyMs: 0.08},
		},
		DotJurisdiction: []JurisdictionOutcome{
			{CaseID: "dot-03", ExpectAllowed: false, ActualAllowed: false, LatencyMs: 0.2},
		},
		ACTRRetention: []RetentionOutcome{
			{CaseID: "actr-01", RetainedIDs: []string{"a-dec-1", "a-got-1"}, MustRetainIDs: []string{"a-dec-1", "a-got-1"}, MustArchiveIDs: []string{"a-triv-1"}, LatencyMs: 0.5},
		},
		WarmCacheScheduling: []SchedulingOutcome{
			{CaseID: "wcs-01", OrderMatched: true, DegradedMatched: true, CoalescedCount: 0, ExpectedCoalescedCount: 0, WarmCacheHitRate: 1.0, LatencyMs: 0.01},
		},
	})

	md := RenderMarkdownReport(after)
	if !strings.Contains(md, "After-Scheme-E+") || !strings.Contains(md, "Violations=0") {
		t.Fatalf("unexpected Markdown report output:\n%s", md)
	}

	cmp := RenderComparisonMarkdown(before, after)
	if !strings.Contains(cmp, "IMPROVED") || !strings.Contains(cmp, "2-adic Pruning Ratio") {
		t.Fatalf("unexpected comparison Markdown output:\n%s", cmp)
	}

	raw, err := RenderJSONReport(after)
	if err != nil {
		t.Fatalf("RenderJSONReport failed: %v", err)
	}
	var decoded BenchmarkReport
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("JSON round-trip failed: %v", err)
	}
	if decoded.TotalCases != after.TotalCases || decoded.DotJurisdiction.ViolationCount != 0 {
		t.Fatalf("decoded JSON mismatch: %+v", decoded)
	}
}

func assertAlmostEqual(t *testing.T, name string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %.6f, want %.6f (tol=%g)", name, got, want, tol)
	}
}
