package session

import (
	"sync"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

const defaultShardCacheCapacity = 128

// ShardCacheKey uniquely identifies an immutable published shard snapshot on
// disk by path, published byte length, and content SHA-256 digest.
type ShardCacheKey struct {
	Path   string
	Bytes  int64
	SHA256 string
}

// ShardCache is a bounded, thread-safe content-addressed cache of decoded
// published JSONL message shards. Callers must treat returned slices as
// read-only.
type ShardCache struct {
	mu      sync.RWMutex
	maxSize int
	entries map[ShardCacheKey][]protocol.TranscriptEvent
	order   []ShardCacheKey
}

// NewShardCache creates a bounded ShardCache. Non-positive capacity falls back
// to defaultShardCacheCapacity.
func NewShardCache(maxEntries int) *ShardCache {
	if maxEntries <= 0 {
		maxEntries = defaultShardCacheCapacity
	}
	return &ShardCache{
		maxSize: maxEntries,
		entries: make(map[ShardCacheKey][]protocol.TranscriptEvent, min(maxEntries, 32)),
		order:   make([]ShardCacheKey, 0, min(maxEntries, 32)),
	}
}

// Get returns the cached decoded rows for an immutable published shard.
// Shards without a published SHA-256 digest or byte length are never cached.
func (c *ShardCache) Get(path string, size int64, sha256 string) ([]protocol.TranscriptEvent, bool) {
	if c == nil || path == "" || size <= 0 || sha256 == "" {
		return nil, false
	}
	key := ShardCacheKey{Path: path, Bytes: size, SHA256: sha256}
	c.mu.RLock()
	rows, ok := c.entries[key]
	c.mu.RUnlock()
	return rows, ok
}

// Put stores decoded rows for an immutable published shard, evicting the oldest
// entry when capacity is reached.
func (c *ShardCache) Put(path string, size int64, sha256 string, rows []protocol.TranscriptEvent) {
	if c == nil || path == "" || size <= 0 || sha256 == "" {
		return
	}
	key := ShardCacheKey{Path: path, Bytes: size, SHA256: sha256}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.entries[key]; exists {
		return
	}
	if len(c.order) >= c.maxSize {
		evict := c.order[0]
		c.order[0] = ShardCacheKey{}
		c.order = c.order[1:]
		delete(c.entries, evict)
	}
	c.entries[key] = rows
	c.order = append(c.order, key)
}

// InvalidatePath removes all cached entries for a shard file path (e.g. after
// LRU eviction or rewind deletes/rewrites the file on disk).
func (c *ShardCache) InvalidatePath(path string) {
	if c == nil || path == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	kept := c.order[:0]
	for _, key := range c.order {
		if key.Path == path {
			delete(c.entries, key)
			continue
		}
		kept = append(kept, key)
	}
	for i := len(kept); i < len(c.order); i++ {
		c.order[i] = ShardCacheKey{}
	}
	c.order = kept
}
