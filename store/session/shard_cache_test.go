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
