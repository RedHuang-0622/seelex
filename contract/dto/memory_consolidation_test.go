package dto

import (
	"encoding/json"
	"testing"
	"time"
)

func TestDefaultMemoryConsolidationConfigAndValidation(t *testing.T) {
	cfg := DefaultMemoryConsolidationConfig()
	if !cfg.Enabled {
		t.Fatal("default config should have Enabled=true")
	}
	if cfg.IdleCooldown != 180*time.Second {
		t.Fatalf("IdleCooldown = %s, want 180s", cfg.IdleCooldown)
	}
	if cfg.CacheTTL != 300*time.Second {
		t.Fatalf("CacheTTL = %s, want 300s", cfg.CacheTTL)
	}
	if cfg.SafetyMargin != 20*time.Second {
		t.Fatalf("SafetyMargin = %s, want 20s", cfg.SafetyMargin)
	}
	if cfg.MaxConcurrentSlots < 1 {
		t.Fatalf("MaxConcurrentSlots = %d, want >= 1", cfg.MaxConcurrentSlots)
	}
	if cfg.MinHashHighThreshold != 0.85 {
		t.Fatalf("MinHashHighThreshold = %v, want 0.85", cfg.MinHashHighThreshold)
	}
	if cfg.MinHashMidThreshold != 0.35 {
		t.Fatalf("MinHashMidThreshold = %v, want 0.35", cfg.MinHashMidThreshold)
	}
	if cfg.ACTRDecay != 0.5 {
		t.Fatalf("ACTRDecay = %v, want 0.5", cfg.ACTRDecay)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config Validate() failed: %v", err)
	}

	// JSON round-trip
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	var back MemoryConsolidationConfig
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}
	if back != cfg {
		t.Fatalf("config round-trip mismatch: got %+v, want %+v", back, cfg)
	}

	// Invalid cases
	cases := []struct {
		name   string
		mutate func(*MemoryConsolidationConfig)
	}{
		{"negative_idle", func(c *MemoryConsolidationConfig) { c.IdleCooldown = -time.Second }},
		{"zero_ttl", func(c *MemoryConsolidationConfig) { c.CacheTTL = 0 }},
		{"negative_margin", func(c *MemoryConsolidationConfig) { c.SafetyMargin = -time.Second }},
		{"margin_ge_ttl", func(c *MemoryConsolidationConfig) { c.SafetyMargin = c.CacheTTL }},
		{"zero_slots", func(c *MemoryConsolidationConfig) { c.MaxConcurrentSlots = 0 }},
		{"mid_gt_high", func(c *MemoryConsolidationConfig) { c.MinHashMidThreshold = 0.9; c.MinHashHighThreshold = 0.8 }},
		{"high_gt_1", func(c *MemoryConsolidationConfig) { c.MinHashHighThreshold = 1.2 }},
		{"decay_zero", func(c *MemoryConsolidationConfig) { c.ACTRDecay = 0 }},
		{"decay_one", func(c *MemoryConsolidationConfig) { c.ACTRDecay = 1.0 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bad := DefaultMemoryConsolidationConfig()
			tc.mutate(&bad)
			if err := bad.Validate(); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestMemorySourceKindVocabulary(t *testing.T) {
	want := []MemorySourceKind{
		MemorySourceSession,
		MemorySourceL1Promotion,
		MemorySourceDotChat,
		MemorySourceManagedWorker,
	}
	got := MemorySourceKinds()
	if len(got) != len(want) {
		t.Fatalf("MemorySourceKinds len = %d, want %d", len(got), len(want))
	}
	for i, k := range want {
		if got[i] != k {
			t.Fatalf("kind[%d] = %q, want %q", i, got[i], k)
		}
		if !IsKnownMemorySourceKind(string(k)) {
			t.Fatalf("IsKnownMemorySourceKind(%q) = false", k)
		}
	}
	if IsKnownMemorySourceKind("dream") || IsKnownMemorySourceKind("") {
		t.Fatal("unknown or empty source kind should not be accepted")
	}
}

func TestMemoryEntitiesJSONRoundTripAndValidation(t *testing.T) {
	ref := MemorySourceRef{SessionID: "sess-1", EventFrom: 10, EventTo: 42}
	if ref.IsZero() {
		t.Fatal("non-zero ref reported IsZero")
	}
	if err := ref.Validate(); err != nil {
		t.Fatalf("valid ref failed: %v", err)
	}
	if err := (MemorySourceRef{SessionID: "sess-1", EventFrom: 50, EventTo: 10}).Validate(); err == nil {
		t.Fatal("inverted source_ref range should fail")
	}
	if err := (MemorySourceRef{EventFrom: 1, EventTo: 5}).Validate(); err == nil {
		t.Fatal("source_ref without session_id should fail")
	}
	if err := (MemorySourceRef{}).Validate(); err != nil {
		t.Fatalf("zero source_ref should be valid for legacy rows: %v", err)
	}

	key := RationalKey{P: 3, Q: 2}
	if key.IsZero() || !key.Valid() {
		t.Fatalf("RationalKey{3,2} should be valid and non-zero")
	}
	if !(RationalKey{}).IsZero() || (RationalKey{P: 1, Q: 0}).Valid() {
		t.Fatal("zero or q=0 RationalKey validation mismatch")
	}

	act := MemoryActivation{Hits: 7, LastUsedTS: 1798185600}
	query := MemoryRangeQuery{
		LineFrom:   1,
		LineTo:     60,
		Contains:   "timestamp",
		Kind:       "decision",
		SourceKind: MemorySourceSession,
		Limit:      12,
	}
	if err := query.Validate(); err != nil {
		t.Fatalf("valid query failed: %v", err)
	}
	if err := (MemoryRangeQuery{LineFrom: 50, LineTo: 10}).Validate(); err == nil {
		t.Fatal("inverted range query should fail")
	}
	if err := (MemoryRangeQuery{Limit: -1}).Validate(); err == nil {
		t.Fatal("negative limit should fail")
	}
	if err := (MemoryRangeQuery{SourceKind: "invalid"}).Validate(); err == nil {
		t.Fatal("unknown source_kind should fail")
	}

	started := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	finished := started.Add(4 * time.Second)
	status := MemoryConsolidationStatus{
		Running:            true,
		DaemonPID:          4321,
		ActiveRuns:         1,
		MaxConcurrentSlots: 2,
		Queues: []MemoryQueueDepth{
			{QueueKey: "project:p-1", Pending: 2, Coalesced: 3, Active: true},
			{QueueKey: "global", Pending: 1, Active: false},
		},
		PausedScopes: []string{"dot:atlas"},
		LastRun: &MemoryConsolidationReport{
			ConsolidationID: "cons-001",
			Scope:           "project",
			ProjectID:       "p-1",
			SessionID:       "sess-1",
			SourceKind:      MemorySourceSession,
			LineFrom:        1,
			LineTo:          20,
			WarmCacheHit:    true,
			Added:           []string{"m-001"},
			Updated:         []string{"m-000"},
			PromotedL2:      []string{"g-001"},
			MarkedRecheck:   []string{"g-000"},
			Skipped:         []MemoryConsolidationSkipItem{{ID: "m-sec", Reason: "secret_detected"}},
			UsedTokens:      4096,
			DurationMS:      3850,
			StartedAt:       started,
			FinishedAt:      finished,
		},
		L2Dedupe: MemoryL2DedupeStats{
			TotalCandidates: 10,
			MergedRefOnly:   4,
			MergedSemantic:  2,
			InsertedFresh:   4,
		},
		UpdatedAt: finished,
	}

	type bundle struct {
		Ref    MemorySourceRef           `json:"ref"`
		Key    RationalKey               `json:"key"`
		Act    MemoryActivation          `json:"act"`
		Query  MemoryRangeQuery          `json:"query"`
		Status MemoryConsolidationStatus `json:"status"`
	}
	in := bundle{Ref: ref, Key: key, Act: act, Query: query, Status: status}
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal bundle: %v", err)
	}
	var out bundle
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("unmarshal bundle: %v", err)
	}
	if out.Ref != in.Ref || out.Key != in.Key || out.Act != in.Act || out.Query != in.Query {
		t.Fatalf("primitive DTO round-trip mismatch: got %+v, want %+v", out, in)
	}
	if out.Status.DaemonPID != 4321 || len(out.Status.Queues) != 2 || len(out.Status.PausedScopes) != 1 {
		t.Fatalf("status round-trip mismatch: %+v", out.Status)
	}
	if out.Status.L2Dedupe != status.L2Dedupe {
		t.Fatalf("l2 dedupe stats mismatch: got %+v, want %+v", out.Status.L2Dedupe, status.L2Dedupe)
	}
	if out.Status.LastRun == nil || out.Status.LastRun.ConsolidationID != "cons-001" || !out.Status.LastRun.WarmCacheHit {
		t.Fatalf("last_run round-trip mismatch: %+v", out.Status.LastRun)
	}
	if !out.Status.LastRun.StartedAt.Equal(started) || !out.Status.LastRun.FinishedAt.Equal(finished) {
		t.Fatalf("timestamps mismatch: %+v", out.Status.LastRun)
	}
}
