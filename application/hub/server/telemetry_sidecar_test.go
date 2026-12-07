package server

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestTelemetrySidecarManagerCustomScriptAndFiltering(t *testing.T) {
	var scriptCmd string
	if pyCmd, err := resolvePythonCommand("dummy.py"); err == nil && len(pyCmd) > 0 {
		scriptFile := filepath.Join(t.TempDir(), "custom_monitor.py")
		scriptBody := "import json, sys\nprint(json.dumps({'memory':{'hub_mb':28.5,'gui_mb':112.0,'dot_mb':41.2,'sessions_mb':{'s1':50.1}}}), flush=True)\n"
		if err := os.WriteFile(scriptFile, []byte(scriptBody), 0o600); err != nil {
			t.Fatal(err)
		}
		scriptCmd = "python " + scriptFile
	} else {
		scriptFile := filepath.Join(t.TempDir(), "custom_monitor.cjs")
		scriptBody := `console.log(JSON.stringify({memory:{hub_mb:28.5,gui_mb:112.0,dot_mb:41.2,sessions_mb:{s1:50.1}}}));`
		if err := os.WriteFile(scriptFile, []byte(scriptBody), 0o600); err != nil {
			t.Fatal(err)
		}
		scriptCmd = "node " + scriptFile
	}

	var mu sync.Mutex
	var got []dto.TelemetrySample
	received := make(chan struct{}, 1)

	mgr := NewTelemetrySidecarManager(
		"",
		"pipe-test",
		func() TelemetryTopologySnapshot {
			return TelemetryTopologySnapshot{RunningSessions: 3, LRUCurrent: 5, LRULimit: 8}
		},
		func(sample dto.TelemetrySample) {
			mu.Lock()
			got = append(got, sample)
			mu.Unlock()
			select {
			case received <- struct{}{}:
			default:
			}
		},
	)
	defer mgr.Stop()

	mgr.RecordTurnMetrics(388.5, 97.4)

	err := mgr.Configure(dto.TelemetryConfig{
		Enabled:    true,
		Mode:       "custom",
		ScriptCmd:  scriptCmd,
		IntervalMS: 500,
		Metrics: []string{
			dto.TelemetryMetricTTFT,
			dto.TelemetryMetricCacheHit,
			dto.TelemetryMetricRunningSessions,
			dto.TelemetryMetricLRUPool,
			dto.TelemetryMetricHubMem,
			// Intentionally omit gui_mem to verify filtering.
		},
	})
	if err != nil {
		t.Fatalf("Configure: %v", err)
	}

	select {
	case <-received:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for telemetry sample from external script")
	}

	mu.Lock()
	defer mu.Unlock()
	sample := got[0]
	if sample.TTFTMS == nil || *sample.TTFTMS != 388.5 {
		t.Fatalf("ttft_ms = %v, want 388.5", sample.TTFTMS)
	}
	if sample.CacheHitPct == nil || *sample.CacheHitPct != 97.4 {
		t.Fatalf("cache_hit_pct = %v, want 97.4", sample.CacheHitPct)
	}
	if sample.RunningSessions == nil || *sample.RunningSessions != 3 {
		t.Fatalf("running_sessions = %v, want 3", sample.RunningSessions)
	}
	if sample.LRUPool == nil || sample.LRUPool.Current != 5 || sample.LRUPool.Limit != 8 {
		t.Fatalf("lru_pool = %+v, want 5/8", sample.LRUPool)
	}
	if sample.Memory == nil || sample.Memory.HubMB == nil || *sample.Memory.HubMB != 28.5 {
		t.Fatalf("hub_mb = %+v, want 28.5", sample.Memory)
	}
	if sample.Memory.GUIMB != nil {
		t.Fatalf("gui_mb should be filtered out when not selected, got %v", *sample.Memory.GUIMB)
	}

	// Disabling must stop the external process cleanly.
	if err := mgr.Configure(dto.TelemetryConfig{Enabled: false}); err != nil {
		t.Fatalf("disable Configure: %v", err)
	}
	if pid := mgr.SidecarPID(); pid != 0 {
		t.Fatalf("sidecar pid=%d after disable, want 0", pid)
	}
}
