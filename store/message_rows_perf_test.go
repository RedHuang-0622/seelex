package store

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

func seedMultiShardSession(t *testing.T, totalRows, shardRows int) (*storeEngine, Key) {
	t.Helper()
	engine := newStoreEngine(t.TempDir(), storeroot.Settings{MessageShardRows: shardRows})
	key := Key{ProjectID: "p-perf", SessionID: "s-perf"}
	batch := make([]Event, 0, totalRows)
	for i := 0; i < totalRows; i++ {
		role := "assistant"
		kind := EventKindLLM
		if i%2 == 0 {
			role = "user"
			kind = EventKindUserInput
		}
		batch = append(batch, Event{
			Seq:        uint64(i + 1),
			MessageID:  fmt.Sprintf("msg-%06d", i+1),
			Role:       role,
			Kind:       kind,
			Content:    fmt.Sprintf("content-%06d", i+1),
			TokenCount: 100,
			CreatedAt:  time.Unix(int64(i+1), 0).UTC(),
		})
	}
	if _, err := engine.messageCommit(key, "seed-perf", batch); err != nil {
		t.Fatalf("seedMultiShardSession: %v", err)
	}
	return engine, key
}

// TestMessageRowsShardCacheIsolation verifies that callers mutating slices
// returned by readRows / readTailRowsForSelection cannot corrupt cached shards
// in store.shardCache.
func TestMessageRowsShardCacheIsolation(t *testing.T) {
	engine, key := seedMultiShardSession(t, 250, 100)

	// Warm the shard cache for all 3 shards.
	baseline, err := engine.readRows(key, 1, 0)
	if err != nil {
		t.Fatalf("baseline readRows: %v", err)
	}
	if len(baseline) != 250 {
		t.Fatalf("baseline len = %d, want 250", len(baseline))
	}

	cases := []struct {
		name string
		read func() ([]Event, error)
	}{
		{"single-shard-full", func() ([]Event, error) { return engine.readRows(key, 1, 100) }},
		{"single-shard-partial", func() ([]Event, error) { return engine.readRows(key, 10, 25) }},
		{"multi-shard-partial", func() ([]Event, error) { return engine.readRows(key, 95, 205) }},
		{"multi-shard-full", func() ([]Event, error) { return engine.readRows(key, 1, 0) }},
		{"tail-selection", func() ([]Event, error) { return engine.readTailRowsForSelection(key, 200_000, 4) }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := tc.read()
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			if len(rows) == 0 {
				t.Fatalf("expected non-empty rows")
			}
			origSeq := rows[0].Seq
			origContent := rows[0].Content
			// Mutate returned slice elements and append to it.
			rows[0].Content = "CORRUPTED-BY-CALLER"
			rows[0].Seq = 999999
			_ = append(rows, Event{Seq: 888888, Content: "APPENDED-BY-CALLER"})

			// Re-read and verify cache is completely untouched.
			fresh, err := tc.read()
			if err != nil {
				t.Fatalf("re-read: %v", err)
			}
			if fresh[0].Seq != origSeq || fresh[0].Content != origContent {
				t.Fatalf("shard cache corrupted: got seq=%d content=%q, want seq=%d content=%q",
					fresh[0].Seq, fresh[0].Content, origSeq, origContent)
			}
		})
	}
}

// TestDecodePublishedRowsPartialShardParity verifies exact parity across
// single-shard, partial-shard, cross-shard, and out-of-bounds ranges.
func TestDecodePublishedRowsPartialShardParity(t *testing.T) {
	engine, key := seedMultiShardSession(t, 250, 100)
	all, err := engine.readRows(key, 1, 0)
	if err != nil {
		t.Fatalf("readAll: %v", err)
	}

	ranges := [][2]uint64{
		{1, 1},
		{1, 50},
		{50, 100},
		{1, 100},
		{50, 150},
		{100, 101},
		{101, 200},
		{201, 250},
		{250, 250},
		{251, 300},
		{0, 0},
	}

	for _, r := range ranges {
		got, err := engine.readRows(key, r[0], r[1])
		if err != nil {
			t.Fatalf("readRows(%d,%d): %v", r[0], r[1], err)
		}
		lo, hi := r[0], r[1]
		if lo == 0 {
			lo = 1
		}
		if hi == 0 || hi > 250 {
			hi = 250
		}
		var want []Event
		for _, ev := range all {
			if ev.Seq >= lo && ev.Seq <= hi {
				want = append(want, ev)
			}
		}
		if len(want) == 0 && len(got) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("readRows(%d,%d) mismatch: got len=%d, want len=%d", r[0], r[1], len(got), len(want))
		}
	}
}

// TestDecodeTailRowsCutsAtUserUnitBoundary verifies that decodeTailRows stops
// at the maxUnits-th user boundary instead of copying multiple full shards,
// while preserving exact selectEventTail parity.
func TestDecodeTailRowsCutsAtUserUnitBoundary(t *testing.T) {
	engine, key := seedMultiShardSession(t, 500, 100)
	full, err := engine.readRows(key, 1, 0)
	if err != nil {
		t.Fatalf("readAll: %v", err)
	}
	head, err := engine.readMessageHead(key)
	if err != nil {
		t.Fatalf("readMessageHead: %v", err)
	}

	tailRows, err := engine.decodeTailRows(key, head, 200_000, 4)
	if err != nil {
		t.Fatalf("decodeTailRows: %v", err)
	}
	// With alternating user/assistant rows, 4 units = 8 rows.
	// Before optimization, decodeTailRows copied 200 rows (2 full shards).
	if len(tailRows) > 16 {
		t.Fatalf("decodeTailRows copied %d rows for maxUnits=4 (expected <=16, i.e. cut at user unit boundary)", len(tailRows))
	}
	want := selectEventTail(full, 200_000, 4)
	got := selectEventTail(tailRows, 200_000, 4)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("selectEventTail parity mismatch: got %d rows, want %d rows", len(got), len(want))
	}
}

// TestDecodeTailRowsCrossShardToolChainParity verifies that when a single turn
// has a long tool chain spanning a shard boundary, decodeTailRows still walks
// back across shards and produces exact selectEventTail parity.
func TestDecodeTailRowsCrossShardToolChainParity(t *testing.T) {
	engine := newStoreEngine(t.TempDir(), storeroot.Settings{MessageShardRows: 20})
	key := Key{ProjectID: "p-tool", SessionID: "s-tool"}
	var batch []Event
	seq := uint64(1)
	// First 2 normal turns.
	for i := 0; i < 2; i++ {
		batch = append(batch,
			Event{Seq: seq, Role: "user", Kind: EventKindUserInput, Content: fmt.Sprintf("u-%d", i), TokenCount: 10},
			Event{Seq: seq + 1, Role: "assistant", Kind: EventKindLLM, Content: fmt.Sprintf("a-%d", i), TokenCount: 10},
		)
		seq += 2
	}
	// Then 1 user turn followed by 25 assistant/tool pairs spanning across shards.
	batch = append(batch, Event{Seq: seq, Role: "user", Kind: EventKindUserInput, Content: "big-turn", TokenCount: 10})
	seq++
	for i := 0; i < 25; i++ {
		callID := fmt.Sprintf("call-%d", i)
		batch = append(batch,
			Event{Seq: seq, Role: "assistant", Kind: EventKindToolCall, ToolCalls: []EventToolCall{{ID: callID, Name: "read", Arguments: "{}"}}, TokenCount: 10},
			Event{Seq: seq + 1, Role: "tool", Kind: EventKindToolOutput, ToolCallID: callID, Content: "ok", TokenCount: 10},
		)
		seq += 2
	}
	batch = append(batch, Event{Seq: seq, Role: "assistant", Kind: EventKindLLM, Content: "done", TokenCount: 10})

	if _, err := engine.messageCommit(key, "tool-chain", batch); err != nil {
		t.Fatalf("commit: %v", err)
	}
	full, err := engine.readRows(key, 1, 0)
	if err != nil {
		t.Fatalf("readAll: %v", err)
	}
	for _, maxUnits := range []int{1, 2, 3, 4} {
		tailRows, err := engine.readTailRowsForSelection(key, 200_000, maxUnits)
		if err != nil {
			t.Fatalf("readTailRowsForSelection(maxUnits=%d): %v", maxUnits, err)
		}
		want := selectEventTail(full, 200_000, maxUnits)
		got := selectEventTail(tailRows, 200_000, maxUnits)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("maxUnits=%d parity mismatch: got %d rows, want %d rows", maxUnits, len(got), len(want))
		}
	}
}

// TestVisitPublishedRowsZeroCopyAndParity verifies that visitPublishedRows
// streams directly from shardCache without copying []Event, supports early
// stop, and matches decodePublishedRows exactly.
func TestVisitPublishedRowsZeroCopyAndParity(t *testing.T) {
	engine, key := seedMultiShardSession(t, 250, 100)
	head, err := engine.readMessageHead(key)
	if err != nil {
		t.Fatalf("readMessageHead: %v", err)
	}
	// Warm shardCache.
	wantAll, err := engine.decodePublishedRows(key, head, 1, 0)
	if err != nil {
		t.Fatalf("decodePublishedRows: %v", err)
	}

	// Parity on partial multi-shard range [50, 210].
	wantRange, err := engine.decodePublishedRows(key, head, 50, 210)
	if err != nil {
		t.Fatalf("decodePublishedRows range: %v", err)
	}
	var gotRange []Event
	if err := visitPublishedRows(engine, key, head, 50, 210, func(row Event) bool {
		gotRange = append(gotRange, row)
		return true
	}); err != nil {
		t.Fatalf("visitPublishedRows range: %v", err)
	}
	if !reflect.DeepEqual(gotRange, wantRange) {
		t.Fatalf("visitPublishedRows range mismatch: got %d, want %d", len(gotRange), len(wantRange))
	}

	// Early stop after 7 rows.
	count := 0
	if err := visitPublishedRows(engine, key, head, 1, 0, func(row Event) bool {
		count++
		return count < 7
	}); err != nil {
		t.Fatalf("visitPublishedRows early stop: %v", err)
	}
	if count != 7 {
		t.Fatalf("early stop visited %d rows, want 7", count)
	}

	// Zero-copy check: visiting all 250 cached rows should NOT allocate a
	// 250-element []Event slice (~112 KB).
	var sumSeq uint64
	allocs := testing.AllocsPerRun(50, func() {
		sumSeq = 0
		_ = visitPublishedRows(engine, key, head, 1, 0, func(row Event) bool {
			sumSeq += row.Seq
			return true
		})
	})
	if sumSeq != uint64(len(wantAll)*(len(wantAll)+1)/2) {
		t.Fatalf("sumSeq = %d, unexpected", sumSeq)
	}
	// Only small path strings (<= 10 allocs), never a big []Event copy.
	if allocs > 10 {
		t.Fatalf("visitPublishedRows allocs = %.1f, want <= 10", allocs)
	}
}
