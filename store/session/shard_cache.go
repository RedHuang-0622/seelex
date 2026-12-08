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

// ShardProviderSummary summarizes how protocol.CompleteEventUnits classifies
// the rows of a single shard when entered with no open tool chain from a
// preceding shard.
type ShardProviderSummary struct {
	// ProviderCount is the number of rows in this shard emitted by
	// CompleteEventUnits when no tool call is open at shard entry.
	ProviderCount int
	// StartsWithTool is true when the first row has Role == "tool".
	// A shard with !StartsWithTool is unaffected by any open tool chain at the
	// end of the preceding shard.
	StartsWithTool bool
	// EndsWithOpenTool is true when the shard ends inside an assistant tool
	// chain that still has unanswered tool_call IDs.
	EndsWithOpenTool bool
	// AllIncluded is true when every row in the shard is emitted as a provider
	// message and !StartsWithTool (1:1 row-to-message index mapping).
	AllIncluded bool
	// Ordered is true when rows are non-decreasing by Seq.
	Ordered bool
}

// VisitShardProviderRows streams the provider-visible rows of a single shard
// using the exact inclusion rules of protocol.CompleteEventUnits (when entered
// with no open tool chain). Returning false from visit stops early.
// It reports whether the shard ended with an open tool chain (meaningful only
// when iteration completed without early stop).
func VisitShardProviderRows(rows []protocol.TranscriptEvent, visit func(protocol.TranscriptEvent) bool) bool {
	endsWithOpenTool := false
	for index := 0; index < len(rows); {
		event := rows[index]
		switch {
		case event.Role == "user":
			if !visit(event) {
				return false
			}
			index++
		case event.Role == "assistant" && len(event.ToolCalls) == 0:
			if !visit(event) {
				return false
			}
			index++
		case event.Role == "assistant" && len(event.ToolCalls) > 0:
			calls := event.ToolCalls
			if len(calls) == 1 {
				callID := calls[0].ID
				if callID == "" {
					index++
					continue
				}
				if !visit(event) {
					return false
				}
				j := index + 1
				matched := false
				if j < len(rows) && rows[j].Role == "tool" && rows[j].ToolCallID == callID {
					if !visit(rows[j]) {
						return false
					}
					matched = true
					j++
				}
				if j == len(rows) && !matched {
					endsWithOpenTool = true
				}
				index = j
				continue
			}
			wanted := make(map[string]struct{}, len(calls))
			valid := true
			for _, call := range calls {
				if call.ID == "" {
					valid = false
					break
				}
				if _, dup := wanted[call.ID]; dup {
					valid = false
					break
				}
				wanted[call.ID] = struct{}{}
			}
			if !valid {
				index++
				continue
			}
			if !visit(event) {
				return false
			}
			seen := make(map[string]struct{}, len(wanted))
			j := index + 1
			for j < len(rows) && len(seen) < len(wanted) {
				next := rows[j]
				if next.Role != "tool" {
					break
				}
				if _, ok := wanted[next.ToolCallID]; !ok {
					break
				}
				if _, dup := seen[next.ToolCallID]; dup {
					break
				}
				seen[next.ToolCallID] = struct{}{}
				if !visit(next) {
					return false
				}
				j++
			}
			if j == len(rows) && len(seen) < len(wanted) {
				endsWithOpenTool = true
			}
			index = j
		default:
			index++
		}
	}
	return endsWithOpenTool
}

// SummarizeShardProviderRows computes the provider-message summary for one
// decoded shard in a single allocation-free pass.
func SummarizeShardProviderRows(rows []protocol.TranscriptEvent) ShardProviderSummary {
	summary := ShardProviderSummary{
		StartsWithTool: len(rows) > 0 && rows[0].Role == "tool",
		Ordered:        true,
	}
	for i := 1; i < len(rows); i++ {
		if rows[i].Seq < rows[i-1].Seq {
			summary.Ordered = false
			break
		}
	}
	summary.EndsWithOpenTool = VisitShardProviderRows(rows, func(protocol.TranscriptEvent) bool {
		summary.ProviderCount++
		return true
	})
	summary.AllIncluded = !summary.StartsWithTool && summary.ProviderCount == len(rows)
	return summary
}

type shardCacheEntry struct {
	rows    []protocol.TranscriptEvent
	summary ShardProviderSummary
}

// ShardCache is a bounded, thread-safe content-addressed cache of decoded
// published JSONL message shards. Callers must treat returned slices as
// read-only.
type ShardCache struct {
	mu      sync.RWMutex
	maxSize int
	entries map[ShardCacheKey]shardCacheEntry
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
		entries: make(map[ShardCacheKey]shardCacheEntry, min(maxEntries, 32)),
		order:   make([]ShardCacheKey, 0, min(maxEntries, 32)),
	}
}

// Get returns the cached decoded rows for an immutable published shard.
// Shards without a published SHA-256 digest or byte length are never cached.
func (c *ShardCache) Get(path string, size int64, sha256 string) ([]protocol.TranscriptEvent, bool) {
	rows, _, ok := c.GetWithSummary(path, size, sha256)
	return rows, ok
}

// GetWithSummary returns the cached decoded rows and precomputed provider
// summary for an immutable published shard.
func (c *ShardCache) GetWithSummary(path string, size int64, sha256 string) ([]protocol.TranscriptEvent, ShardProviderSummary, bool) {
	if c == nil || path == "" || size <= 0 || sha256 == "" {
		return nil, ShardProviderSummary{}, false
	}
	key := ShardCacheKey{Path: path, Bytes: size, SHA256: sha256}
	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok {
		return nil, ShardProviderSummary{}, false
	}
	return entry.rows, entry.summary, true
}

// Put stores decoded rows for an immutable published shard, evicting the oldest
// entry when capacity is reached.
func (c *ShardCache) Put(path string, size int64, sha256 string, rows []protocol.TranscriptEvent) {
	if c == nil || path == "" || size <= 0 || sha256 == "" {
		return
	}
	key := ShardCacheKey{Path: path, Bytes: size, SHA256: sha256}
	summary := SummarizeShardProviderRows(rows)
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
	c.entries[key] = shardCacheEntry{rows: rows, summary: summary}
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
