package hub

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestMemoryRPCMethodNamesRegistered(t *testing.T) {
	want := []struct {
		constant string
		literal  string
	}{
		{MethodMemoryEnqueue, "memory.enqueue"},
		{MethodMemoryStatus, "memory.status"},
		{MethodMemoryRollback, "memory.rollback"},
		{MethodMemoryPause, "memory.pause"},
		{MethodMemoryResume, "memory.resume"},
		{MethodSessionComposerActivity, "session.composer_activity"},
	}
	for _, tc := range want {
		if tc.constant != tc.literal {
			t.Fatalf("constant = %q, want %q", tc.constant, tc.literal)
		}
		if !IsKnownMethod(tc.constant) {
			t.Fatalf("IsKnownMethod(%q) = false", tc.constant)
		}
		dir, ok := MethodDirectionOf(tc.constant)
		if !ok || dir != DirectionDriverToBoard {
			t.Fatalf("MethodDirectionOf(%q) = %q,%v; want %q,true", tc.constant, dir, ok, DirectionDriverToBoard)
		}
		frame, err := NewRequestFrame("req-1", tc.constant, map[string]any{})
		if err != nil {
			t.Fatalf("NewRequestFrame(%q) failed: %v", tc.constant, err)
		}
		encoded, err := EncodeFrame(frame)
		if err != nil {
			t.Fatalf("EncodeFrame(%q) failed: %v", tc.constant, err)
		}
		if _, err := DecodeFrame(encoded); err != nil {
			t.Fatalf("DecodeFrame(%q) failed: %v", tc.constant, err)
		}
	}
}

func TestMemoryRPCJSONRoundTripAndValidation(t *testing.T) {
	now := time.Date(2026, 12, 25, 8, 30, 0, 0, time.UTC)
	expire := now.Add(300 * time.Second)

	enqueueReq := MemoryEnqueueRequest{
		ProjectID:      "proj-1",
		BaseDir:        "/workspace/demo",
		Scope:          "project",
		DotID:          "dot-atlas",
		SessionID:      "sess-100",
		RightLine:      42,
		TokenEstimate:  38000,
		ExpireAt:       expire,
		DeltaText:      "switched timestamp storage from string to unix int64",
		ReplaySnapshot: []byte(`{"messages":[{"role":"user","content":"hello"}]}`),
		SourceKind:     dto.MemorySourceSession,
		WorkerDeliveries: []MemoryWorkerDelivery{
			{
				ProjectID: "proj-1",
				SessionID: "sess-100",
				LineFrom:  21,
				LineTo:    42,
				Summary:   "migrated schema timestamps to int64",
				EntryIDs:  []string{"m-002"},
			},
		},
	}
	if err := enqueueReq.Validate(); err != nil {
		t.Fatalf("enqueueReq.Validate() failed: %v", err)
	}
	if err := (MemoryEnqueueRequest{}).Validate(); err == nil {
		t.Fatal("empty enqueueReq should fail")
	}
	if err := (MemoryEnqueueRequest{Scope: "project", SourceKind: "bogus"}).Validate(); err == nil {
		t.Fatal("unknown source_kind should fail")
	}
	if err := (MemoryEnqueueRequest{Scope: "project", TokenEstimate: -1}).Validate(); err == nil {
		t.Fatal("negative token_estimate should fail")
	}

	raw, err := json.Marshal(enqueueReq)
	if err != nil {
		t.Fatalf("marshal enqueueReq: %v", err)
	}
	var enqueueBack MemoryEnqueueRequest
	if err := json.Unmarshal(raw, &enqueueBack); err != nil {
		t.Fatalf("unmarshal enqueueReq: %v", err)
	}
	if enqueueBack.ProjectID != enqueueReq.ProjectID ||
		enqueueBack.SessionID != enqueueReq.SessionID ||
		enqueueBack.RightLine != enqueueReq.RightLine ||
		enqueueBack.TokenEstimate != enqueueReq.TokenEstimate ||
		!enqueueBack.ExpireAt.Equal(expire) ||
		string(enqueueBack.ReplaySnapshot) != string(enqueueReq.ReplaySnapshot) ||
		enqueueBack.SourceKind != dto.MemorySourceSession ||
		len(enqueueBack.WorkerDeliveries) != 1 ||
		enqueueBack.WorkerDeliveries[0].Summary != enqueueReq.WorkerDeliveries[0].Summary {
		t.Fatalf("enqueueReq round-trip mismatch: got %+v", enqueueBack)
	}

	enqueueResp := MemoryEnqueueResponse{
		Accepted:   true,
		Coalesced:  true,
		QueueKey:   "project:proj-1",
		QueueDepth: 3,
	}
	assertJSONRoundTrip(t, enqueueResp)

	statusReq := MemoryStatusRequest{Scope: "project", ProjectID: "proj-1"}
	assertJSONRoundTrip(t, statusReq)

	statusResp := MemoryStatusResponse{
		Status: dto.MemoryConsolidationStatus{
			Running:            true,
			DaemonPID:          7777,
			ActiveRuns:         1,
			MaxConcurrentSlots: 2,
			L2Dedupe:           dto.MemoryL2DedupeStats{TotalCandidates: 5, MergedRefOnly: 2, InsertedFresh: 3},
		},
	}
	assertJSONRoundTrip(t, statusResp)

	rollbackReq := MemoryRollbackRequest{
		Scope:           "project",
		ProjectID:       "proj-1",
		BaseDir:         "/workspace/demo",
		ConsolidationID: "cons-123",
	}
	if err := rollbackReq.Validate(); err != nil {
		t.Fatalf("rollbackReq.Validate() failed: %v", err)
	}
	if err := (MemoryRollbackRequest{Scope: "project"}).Validate(); err == nil {
		t.Fatal("missing consolidation_id should fail")
	}
	assertJSONRoundTrip(t, rollbackReq)
	assertJSONRoundTrip(t, MemoryRollbackResponse{
		ConsolidationID: "cons-123",
		Scope:           "project",
		Restored:        2,
		Removed:         1,
		MarkdownBytes:   512,
	})

	pauseReq := MemoryPauseRequest{Scope: "project", ProjectID: "proj-1", Reason: "maintenance"}
	if err := pauseReq.Validate(); err != nil {
		t.Fatalf("pauseReq.Validate() failed: %v", err)
	}
	if err := (MemoryPauseRequest{}).Validate(); err == nil {
		t.Fatal("empty pauseReq should fail")
	}
	assertJSONRoundTrip(t, pauseReq)
	assertJSONRoundTrip(t, MemoryPauseResponse{ScopeKey: "project:proj-1", Paused: true})

	activityReq := ComposerActivityRequest{SessionID: "sess-100", ProjectID: "proj-1", Timestamp: now}
	if err := activityReq.Validate(); err != nil {
		t.Fatalf("activityReq.Validate() failed: %v", err)
	}
	if err := (ComposerActivityRequest{}).Validate(); err == nil {
		t.Fatal("empty activityReq should fail")
	}
	assertJSONRoundTrip(t, activityReq)

	nextAt := now.Add(180 * time.Second)
	activityResp := ComposerActivityResponse{Accepted: true, NextConsolidationAt: &nextAt}
	actData, err := json.Marshal(activityResp)
	if err != nil {
		t.Fatalf("marshal activityResp: %v", err)
	}
	var actBack ComposerActivityResponse
	if err := json.Unmarshal(actData, &actBack); err != nil {
		t.Fatalf("unmarshal activityResp: %v", err)
	}
	if !actBack.Accepted || actBack.NextConsolidationAt == nil || !actBack.NextConsolidationAt.Equal(nextAt) {
		t.Fatalf("activityResp round-trip mismatch: %+v", actBack)
	}

	nilNextData, err := json.Marshal(ComposerActivityResponse{Accepted: true})
	if err != nil {
		t.Fatalf("marshal nil next activityResp: %v", err)
	}
	if strings.Contains(string(nilNextData), "next_consolidation_at") {
		t.Fatalf("nil NextConsolidationAt should be omitted: %s", nilNextData)
	}
}

func assertJSONRoundTrip[T any](t *testing.T, value T) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %T: %v", value, err)
	}
	var back T
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatalf("unmarshal %T: %v", value, err)
	}
	reencoded, err := json.Marshal(back)
	if err != nil {
		t.Fatalf("remarshal %T: %v", value, err)
	}
	if string(reencoded) != string(data) {
		t.Fatalf("JSON round-trip mismatch for %T:\n got: %s\nwant: %s", value, reencoded, data)
	}
}
