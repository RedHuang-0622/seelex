package server

import (
	"bytes"
	"encoding/json"
	"math"
	"sync"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type turnTimingState struct {
	startedAt    time.Time
	ttftRecorded bool
}

// telemetryMetricsTracker observes live host events in Hub to derive real
// TTFT (ms) and prompt cache hit (%) without touching any business hot-path lock.
type telemetryMetricsTracker struct {
	mu    sync.Mutex
	turns map[string]turnTimingState
}

func newTelemetryMetricsTracker() *telemetryMetricsTracker {
	return &telemetryMetricsTracker{
		turns: make(map[string]turnTimingState),
	}
}

func (s *Server) observeTelemetryEvents(sessionID string, events []contracthub.HostEvent) {
	if s == nil || s.telemetry == nil || s.telemetryMetrics == nil || len(events) == 0 {
		return
	}
	s.telemetryMetrics.Observe(sessionID, events, s.opts.Now().UTC(), s.telemetry)
}

// Observe updates per-session turn timing and forwards derived TTFT / cache hit
// readings to the TelemetrySidecarManager.
func (t *telemetryMetricsTracker) Observe(sessionID string, events []contracthub.HostEvent, now time.Time, sink *TelemetrySidecarManager) {
	if t == nil || sink == nil || sessionID == "" {
		return
	}
	for _, ev := range events {
		evAt := ev.At
		if evAt.IsZero() {
			evAt = now
		} else {
			evAt = evAt.UTC()
		}
		kind := ev.Kind
		payload := ev.Payload

		// Unwrap application.event envelope when present so message.delta /
		// runtime.changed / context.usage are also observed uniformly.
		innerKind := ""
		var innerPayload json.RawMessage
		if kind == contracthub.HostEventApplication && len(payload) > 0 {
			var env contracthub.ApplicationEventPayload
			if json.Unmarshal(payload, &env) == nil && env.Kind != "" {
				innerKind = env.Kind
				innerPayload = env.Payload
			}
		}

		switch {
		case kind == contracthub.HostEventTurnStarted || innerKind == "turn.started":
			t.mu.Lock()
			t.turns[sessionID] = turnTimingState{startedAt: evAt}
			t.mu.Unlock()

		case kind == contracthub.HostEventItemDelta || innerKind == "message.delta" || innerKind == "item.delta":
			t.mu.Lock()
			st, ok := t.turns[sessionID]
			if ok && !st.ttftRecorded && !st.startedAt.IsZero() {
				ms := evAt.Sub(st.startedAt).Seconds() * 1000.0
				if ms < 0 {
					ms = 0
				}
				st.ttftRecorded = true
				t.turns[sessionID] = st
				t.mu.Unlock()
				sink.RecordTTFT(math.Round(ms*10) / 10)
			} else {
				t.mu.Unlock()
			}

		case contracthub.IsTerminalTurnEvent(kind):
			if pct, ok := extractCacheHitPct(payload); ok {
				sink.RecordCacheHit(pct)
			}
			t.mu.Lock()
			delete(t.turns, sessionID)
			t.mu.Unlock()
		}

		if len(innerPayload) > 0 {
			if pct, ok := extractCacheHitPct(innerPayload); ok {
				sink.RecordCacheHit(pct)
			}
		} else if !contracthub.IsTerminalTurnEvent(kind) && len(payload) > 0 {
			if pct, ok := extractCacheHitPct(payload); ok {
				sink.RecordCacheHit(pct)
			}
		}
	}
}

// cacheMetricKeyNeedles 是 cacheHitFromMap 可能读取的全部字段名的公共子串
// （含顶层、usage/context_usage/metrics/runtime.context_usage 嵌套）。payload
// 不含任何一个子串时不可能命中指标，可在 json.Unmarshal 之前直接返回。
// 子串只做"是否值得精确解析"的预过滤：命中后仍走完整 JSON 解析，不做值匹配，
// 因此不会因文本里出现关键词而误判。
var (
	cacheMetricKeyNeedles = [][]byte{
		[]byte("cache_hit"),     // cache_hit_pct, cache_hit_ratio
		[]byte("cached_"),       // cached_input_tokens, cached_tokens
		[]byte("cache_read_"),   // cache_read_input_tokens
		[]byte("actual_prompt"), // actual_prompt
		[]byte("input_tokens"),  // input_tokens, total_input_tokens
		[]byte("prompt_tokens"), // prompt_tokens
	}
	unicodeEscapeMarker = []byte(`\u`)
)

func payloadMayContainCacheMetric(raw []byte) bool {
	// Unicode-escaped 键名（如 cache\u005fhit_pct）是合法 JSON；遇到转义一律回退
	// 精确解析，避免预过滤产生假阴性。
	if bytes.Contains(raw, unicodeEscapeMarker) {
		return true
	}
	for _, needle := range cacheMetricKeyNeedles {
		if bytes.Contains(raw, needle) {
			return true
		}
	}
	return false
}

// extractCacheHitPct scans a JSON event payload for prompt cache hit metrics
// emitted by providers or context usage snapshots.
func extractCacheHitPct(raw json.RawMessage) (float64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	// 轻量字节预过滤：绝大多数 live event payload 不含缓存指标字段，避免为它们
	// 构造整棵 map[string]any（pprof 中该反序列化占 Observe 分配的大头）。
	if !payloadMayContainCacheMetric(raw) {
		return 0, false
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc) == 0 {
		return 0, false
	}
	if pct, ok := cacheHitFromMap(doc); ok {
		return pct, true
	}
	for _, key := range []string{"usage", "context_usage", "metrics"} {
		if sub, ok := doc[key].(map[string]any); ok {
			if pct, ok := cacheHitFromMap(sub); ok {
				return pct, true
			}
		}
	}
	if rt, ok := doc["runtime"].(map[string]any); ok {
		if cu, ok := rt["context_usage"].(map[string]any); ok {
			if pct, ok := cacheHitFromMap(cu); ok {
				return pct, true
			}
		}
	}
	return 0, false
}

func cacheHitFromMap(m map[string]any) (float64, bool) {
	if v, ok := floatField(m, "cache_hit_pct"); ok && v >= 0 {
		return clampPct(v), true
	}
	if v, ok := floatField(m, "cache_hit_ratio"); ok && v >= 0 {
		if v <= 1.0 {
			v *= 100.0
		}
		return clampPct(v), true
	}
	cached, hasCached := firstFloatField(m, "cached_input_tokens", "cache_read_input_tokens", "cached_tokens")
	total, hasTotal := firstFloatField(m, "actual_prompt", "input_tokens", "prompt_tokens", "total_input_tokens")
	if hasCached && hasTotal && total > 0 {
		return clampPct((cached / total) * 100.0), true
	}
	return 0, false
}

func firstFloatField(m map[string]any, keys ...string) (float64, bool) {
	for _, k := range keys {
		if v, ok := floatField(m, k); ok {
			return v, true
		}
	}
	return 0, false
}

func floatField(m map[string]any, key string) (float64, bool) {
	raw, exists := m[key]
	if !exists || raw == nil {
		return 0, false
	}
	v, ok := raw.(float64)
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func clampPct(v float64) float64 {
	if v < 0 {
		v = 0
	}
	if v > 100 {
		v = 100
	}
	return math.Round(v*10) / 10
}
