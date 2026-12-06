package dto

import "time"

// Telemetry metric keys selectable by the user in Settings.
const (
	TelemetryMetricTTFT            = "ttft"
	TelemetryMetricCacheHit        = "cache_hit"
	TelemetryMetricRunningSessions = "running_sessions"
	TelemetryMetricLRUPool         = "lru_pool"
	TelemetryMetricPerSessionMem   = "per_session_mem"
	TelemetryMetricHubMem          = "hub_mem"
	TelemetryMetricGUIMem          = "gui_mem"
	TelemetryMetricDotMem          = "dot_mem"
)

// TelemetryConfig controls the independent out-of-process telemetry sidecar.
// Settings only manages this configuration; live data is rendered in the Status panel.
type TelemetryConfig struct {
	Enabled    bool     `json:"enabled"`
	Mode       string   `json:"mode"`                  // "builtin" | "custom"
	ScriptCmd  string   `json:"script_cmd,omitempty"`  // user command when mode == "custom"
	IntervalMS int      `json:"interval_ms,omitempty"` // sampling interval in ms (default 2000)
	Metrics    []string `json:"metrics,omitempty"`     // enabled TelemetryMetric* keys
}

// Normalize clamps defaults and deduplicates metric keys.
func (c TelemetryConfig) Normalize() TelemetryConfig {
	out := c
	if out.Mode != "custom" {
		out.Mode = "builtin"
	}
	if out.IntervalMS <= 0 {
		out.IntervalMS = 2000
	}
	if out.IntervalMS < 250 {
		out.IntervalMS = 250
	}
	if len(out.Metrics) > 0 {
		seen := make(map[string]struct{}, len(out.Metrics))
		dedup := make([]string, 0, len(out.Metrics))
		for _, m := range out.Metrics {
			if m == "" {
				continue
			}
			if _, ok := seen[m]; !ok {
				seen[m] = struct{}{}
				dedup = append(dedup, m)
			}
		}
		out.Metrics = dedup
	}
	return out
}

// HasMetric reports whether a specific metric key is enabled in this config.
func (c TelemetryConfig) HasMetric(key string) bool {
	if !c.Enabled {
		return false
	}
	for _, m := range c.Metrics {
		if m == key {
			return true
		}
	}
	return false
}

// TelemetryLRUSample reports current resident session count and configured limit.
type TelemetryLRUSample struct {
	Current int `json:"current"`
	Limit   int `json:"limit"`
}

// TelemetryMemorySample carries out-of-process OS memory readings (in MB).
type TelemetryMemorySample struct {
	HubMB      *float64           `json:"hub_mb,omitempty"`
	GUIMB      *float64           `json:"gui_mb,omitempty"`
	DotMB      *float64           `json:"dot_mb,omitempty"`
	SessionsMB map[string]float64 `json:"sessions_mb,omitempty"`
}

// TelemetrySample is one NDJSON frame produced by the external monitor process
// and broadcast through Hub Fanout to subscribed frontends.
type TelemetrySample struct {
	Seq             uint64                 `json:"seq"`
	At              time.Time              `json:"at"`
	Source          string                 `json:"source,omitempty"`
	SidecarPID      int                    `json:"sidecar_pid,omitempty"`
	TTFTMS          *float64               `json:"ttft_ms,omitempty"`
	CacheHitPct     *float64               `json:"cache_hit_pct,omitempty"`
	RunningSessions *int                   `json:"running_sessions,omitempty"`
	LRUPool         *TelemetryLRUSample    `json:"lru_pool,omitempty"`
	Memory          *TelemetryMemorySample `json:"memory,omitempty"`
}
