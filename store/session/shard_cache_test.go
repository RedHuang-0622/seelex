package session

import (
	"fmt"
	"sync"
	"testing"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

func TestShardCacheHitInvalidationAndEviction(t *testing.T) {
	cache := NewShardCache(2)
	r1 := []protocol.TranscriptEvent{{Seq: 1, Content: "a"}}
	r2 := []protocol.TranscriptEvent{{Seq: 2, Content: "b"}}
	r3 := []protocol.TranscriptEvent{{Seq: 3, Content: "c"}}

	// Unkeyed shards (missing sha256 or bytes) must not be cached.
	cache.Put("p1", 10, "", r1)
	if _, ok := cache.Get("p1", 10, ""); ok {
		t.Fatal("expected miss when sha256 is empty")
	}

	cache.Put("p1", 10, "sha1", r1)
	got, ok := cache.Get("p1", 10, "sha1")
	if !ok || len(got) != 1 || got[0].Content != "a" {
		t.Fatalf("unexpected hit: ok=%v got=%v", ok, got)
	}
	// Content change (new sha256/bytes) naturally misses.
	if _, ok := cache.Get("p1", 20, "sha1-v2"); ok {
		t.Fatal("expected miss when digest changes")
	}

	// Capacity bound evicts oldest entry.
	cache.Put("p2", 10, "sha2", r2)
	cache.Put("p3", 10, "sha3", r3)
	if _, ok := cache.Get("p1", 10, "sha1"); ok {
		t.Fatal("expected oldest entry p1 to be evicted")
	}
	if _, ok := cache.Get("p2", 10, "sha2"); !ok {
		t.Fatal("expected p2 to remain cached")
	}
	if _, ok := cache.Get("p3", 10, "sha3"); !ok {
		t.Fatal("expected p3 to remain cached")
	}
}

func TestShardCacheConcurrentAccess(t *testing.T) {
	cache := NewShardCache(16)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				path := fmt.Sprintf("shard-%d", (id+i)%24)
				sha := fmt.Sprintf("sha-%d", i%32)
				cache.Put(path, int64(100+i), sha, []protocol.TranscriptEvent{{Seq: uint64(i)}})
				_, _ = cache.Get(path, int64(100+i), sha)
			}
		}(g)
	}
	wg.Wait()
}

func TestSummarizeAndVisitShardProviderRowsParityWithCompleteEventUnits(t *testing.T) {
	cases := []struct {
		name             string
		rows             []protocol.TranscriptEvent
		wantStartsTool   bool
		wantEndsOpenTool bool
		wantAllIncluded  bool
		wantOrdered      bool
	}{
		{
			name: "simple-user-assistant",
			rows: []protocol.TranscriptEvent{
				{Seq: 1, Role: "user", Content: "hi"},
				{Seq: 2, Role: "assistant", Content: "hello"},
				{Seq: 3, Role: "user", Content: "bye"},
			},
			wantAllIncluded: true,
			wantOrdered:     true,
		},
		{
			name: "mixed-tool-orphan-invalid-internal",
			rows: []protocol.TranscriptEvent{
				{Seq: 1, Role: "user", Content: "u1"},
				{Seq: 2, Role: "assistant", ToolCalls: []protocol.TranscriptToolCall{{ID: "c1", Name: "f"}}},
				{Seq: 3, Role: "tool", ToolCallID: "c1", Content: "r1"},
				{Seq: 4, Role: "tool", ToolCallID: "orphan", Content: "drop"},
				{Seq: 5, Role: "internal", Content: "drop"},
				{Seq: 6, Role: "assistant", ToolCalls: []protocol.TranscriptToolCall{{ID: "", Name: "bad"}}},
				{Seq: 7, Role: "assistant", ToolCalls: []protocol.TranscriptToolCall{{ID: "d1"}, {ID: "d1"}}},
				{Seq: 8, Role: "assistant", ToolCalls: []protocol.TranscriptToolCall{{ID: "m1"}, {ID: "m2"}}},
				{Seq: 9, Role: "tool", ToolCallID: "m2", Content: "r2"},
				{Seq: 10, Role: "tool", ToolCallID: "m1", Content: "r1"},
				{Seq: 11, Role: "assistant", Content: "done"},
			},
			wantOrdered: true,
		},
		{
			name: "ends-with-open-tool",
			rows: []protocol.TranscriptEvent{
				{Seq: 1, Role: "user", Content: "u1"},
				{Seq: 2, Role: "assistant", ToolCalls: []protocol.TranscriptToolCall{{ID: "c1"}, {ID: "c2"}}},
				{Seq: 3, Role: "tool", ToolCallID: "c1", Content: "r1"},
			},
			wantEndsOpenTool: true,
			wantAllIncluded:  true,
			wantOrdered:      true,
		},
		{
			name: "starts-with-tool",
			rows: []protocol.TranscriptEvent{
				{Seq: 1, Role: "tool", ToolCallID: "c2", Content: "r2"},
				{Seq: 2, Role: "assistant", Content: "ok"},
			},
			wantStartsTool: true,
			wantOrdered:    true,
		},
		{
			name: "unordered-seqs",
			rows: []protocol.TranscriptEvent{
				{Seq: 2, Role: "user", Content: "u2"},
				{Seq: 1, Role: "assistant", Content: "a1"},
			},
			wantAllIncluded: true,
			wantOrdered:     false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			units := protocol.CompleteEventUnits(tc.rows)
			var wantSeqs []uint64
			for _, u := range units {
				for _, e := range u {
					wantSeqs = append(wantSeqs, e.Seq)
				}
			}
			var gotSeqs []uint64
			VisitShardProviderRows(tc.rows, func(e protocol.TranscriptEvent) bool {
				gotSeqs = append(gotSeqs, e.Seq)
				return true
			})
			if len(gotSeqs) != len(wantSeqs) {
				t.Fatalf("len=%d want %d (got=%v want=%v)", len(gotSeqs), len(wantSeqs), gotSeqs, wantSeqs)
			}
			for i := range wantSeqs {
				if gotSeqs[i] != wantSeqs[i] {
					t.Fatalf("seq[%d]=%d want %d", i, gotSeqs[i], wantSeqs[i])
				}
			}
			summary := SummarizeShardProviderRows(tc.rows)
			if summary.ProviderCount != len(wantSeqs) {
				t.Fatalf("ProviderCount=%d want %d", summary.ProviderCount, len(wantSeqs))
			}
			if summary.StartsWithTool != tc.wantStartsTool ||
				summary.EndsWithOpenTool != tc.wantEndsOpenTool ||
				summary.AllIncluded != tc.wantAllIncluded ||
				summary.Ordered != tc.wantOrdered {
				t.Fatalf("summary=%+v want startsTool=%v endsOpenTool=%v allIncluded=%v ordered=%v",
					summary, tc.wantStartsTool, tc.wantEndsOpenTool, tc.wantAllIncluded, tc.wantOrdered)
			}
		})
	}
}
