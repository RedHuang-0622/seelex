package server

import (
	"encoding/json"
	"strings"
	"testing"
)

// 缓存命中提取的行为矩阵：顶层 / 各类嵌套 / 旧格式 / 异常 JSON 全部逐条钉住，
// 确保预过滤或定向解析不改变任何指标值与触发条件。
func TestExtractCacheHitPctCompatibilityMatrix(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want float64
		ok   bool
	}{
		{name: "top-level pct", raw: `{"cache_hit_pct":82.3}`, want: 82.3, ok: true},
		{name: "top-level ratio scaled", raw: `{"cache_hit_ratio":0.5}`, want: 50, ok: true},
		{name: "top-level ratio unscaled", raw: `{"cache_hit_ratio":82.0}`, want: 82, ok: true},
		{name: "top-level ratio negative ignored", raw: `{"cache_hit_ratio":-0.2}`, ok: false},
		{name: "pct clamps above 100", raw: `{"cache_hit_pct":120}`, want: 100, ok: true},
		{name: "pct clamps below 0 ignored", raw: `{"cache_hit_pct":-1}`, ok: false},
		{name: "nested usage token ratio", raw: `{"usage":{"cached_input_tokens":820,"input_tokens":1000}}`, want: 82, ok: true},
		{name: "nested context_usage actual_prompt", raw: `{"context_usage":{"cached_tokens":40,"actual_prompt":200}}`, want: 20, ok: true},
		{name: "nested metrics pct", raw: `{"metrics":{"cache_hit_pct":33.34}}`, want: 33.3, ok: true},
		{name: "nested runtime context_usage", raw: `{"runtime":{"context_usage":{"cached_input_tokens":820,"actual_prompt":1000}}}`, want: 82, ok: true},
		{name: "old prompt_tokens format", raw: `{"prompt_tokens":100,"cached_tokens":50}`, want: 50, ok: true},
		{name: "old cache_read_input_tokens", raw: `{"usage":{"cache_read_input_tokens":30,"total_input_tokens":60}}`, want: 50, ok: true},
		{name: "top-level wins over nested", raw: `{"cache_hit_pct":10,"usage":{"cache_hit_pct":90}}`, want: 10, ok: true},
		{name: "usage wins over metrics", raw: `{"usage":{"cache_hit_pct":11},"metrics":{"cache_hit_pct":22}}`, want: 11, ok: true},
		{name: "zero total ignored", raw: `{"cached_input_tokens":10,"input_tokens":0}`, ok: false},
		{name: "string number ignored", raw: `{"cache_hit_pct":"82"}`, ok: false},
		{name: "irrelevant payload", raw: `{"content":"the usage of cache_hit is high but cache_hit_pct is a string","n":1}`, ok: false},
		{name: "empty", raw: ``, ok: false},
		{name: "invalid json", raw: `{bad`, ok: false},
		{name: "json array", raw: `[1,2,3]`, ok: false},
		{name: "json null", raw: `null`, ok: false},
		{name: "escaped key", raw: `{"cache\u005fhit_pct":80}`, want: 80, ok: true},
		{name: "whitespace around key", raw: "{\n  \"cache_hit_pct\" : 61.2\n}", want: 61.2, ok: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := extractCacheHitPct(json.RawMessage(tc.raw))
			if ok != tc.ok {
				t.Fatalf("extractCacheHitPct(%s) ok = %v, want %v (got %v)", tc.raw, ok, tc.ok, got)
			}
			if tc.ok && got != tc.want {
				t.Fatalf("extractCacheHitPct(%s) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}

// 预过滤的行为探针：不含任何缓存指标关键词的大 payload 不得做全量 map 反序列化。
// 修复前 json.Unmarshal 成 map[string]any 会为每个字段分配，AllocsPerRun > 0（红）。
func TestExtractCacheHitPctSkipsUnmarshalForLargeIrrelevantPayload(t *testing.T) {
	big := json.RawMessage(`{"content":"` + strings.Repeat("x", 64*1024) + `","nested":{"text":"hello","n":42}}`)
	// 正确性先钉住：确实没有缓存指标。
	if pct, ok := extractCacheHitPct(big); ok {
		t.Fatalf("irrelevant payload 不应命中缓存指标，got %v", pct)
	}

	var sinkOK bool
	allocs := testing.AllocsPerRun(20, func() {
		_, sinkOK = extractCacheHitPct(big)
	})
	if sinkOK {
		t.Fatal("sink 不应被置为 true")
	}
	if allocs != 0 {
		t.Fatalf("不含缓存关键词的大 payload 走了全量反序列化：%v allocs/op，期望 0", allocs)
	}
}

// 预过滤的探针：可能相关（含关键词）的 payload 仍走精确解析，数字/嵌套不误判。
func TestExtractCacheHitPctParsesRelevantPayloadPrecisely(t *testing.T) {
	raw := json.RawMessage(`{"content":"` + strings.Repeat("y", 32*1024) + `","usage":{"cached_input_tokens":820,"input_tokens":1000}}`)
	pct, ok := extractCacheHitPct(raw)
	if !ok || pct != 82 {
		t.Fatalf("relevant payload = (%v, %v), want (82, true)", pct, ok)
	}

	// 含关键词但值不是数字（嵌套在文本里）不得误判。
	decoy := json.RawMessage(`{"content":"cache_hit_pct usage cached_input_tokens input_tokens","n":1}`)
	if pct, ok := extractCacheHitPct(decoy); ok {
		t.Fatalf("decoy payload 误判为 %v", pct)
	}
}

func BenchmarkExtractCacheHitPctLargeIrrelevantPayload(b *testing.B) {
	raw := json.RawMessage(`{"content":"` + strings.Repeat("x", 64*1024) + `","nested":{"text":"hello","n":42}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = extractCacheHitPct(raw)
	}
}

func BenchmarkExtractCacheHitPctLargeRelevantPayload(b *testing.B) {
	raw := json.RawMessage(`{"content":"` + strings.Repeat("y", 64*1024) + `","usage":{"cached_input_tokens":820,"input_tokens":1000}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = extractCacheHitPct(raw)
	}
}
