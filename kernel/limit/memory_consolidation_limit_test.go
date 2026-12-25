package limit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestMemoryConsolidationDefaultsAndYAMLOverrides(t *testing.T) {
	wantDefault := dto.DefaultMemoryConsolidationConfig()
	if got := DefaultLimits().MemoryConsolidation.ToDTO(); got != wantDefault {
		t.Fatalf("DefaultLimits().MemoryConsolidation.ToDTO() = %+v, want %+v", got, wantDefault)
	}

	cases := []struct {
		name        string
		content     string
		wantEnabled bool
	}{
		{"缺失 limits 段", "", true},
		{"缺失 memory_consolidation 块", "limits:\n  tool_call_timeout: 60\n", true},
		{"块存在但未写 enabled", "limits:\n  memory_consolidation:\n    max_concurrent_slots: 4\n", true},
		{"空块", "limits:\n  memory_consolidation: {}\n", true},
		{"显式关闭", "limits:\n  memory_consolidation:\n    enabled: false\n", false},
		{"显式开启", "limits:\n  memory_consolidation:\n    enabled: true\n", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "seelex.yaml")
			if tc.content != "" {
				if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			loaded, err := LoadLimits(path)
			if err != nil {
				t.Fatalf("LoadLimits: %v", err)
			}
			cfg := loaded.WithDefaults().MemoryConsolidation.ToDTO()
			if cfg.Enabled != tc.wantEnabled {
				t.Fatalf("enabled = %v, want %v (cfg=%+v)", cfg.Enabled, tc.wantEnabled, cfg)
			}
		})
	}

	path := filepath.Join(t.TempDir(), "override.yaml")
	overrideYAML := `limits:
  memory_consolidation:
    enabled: true
    idle_cooldown: "120s"
    cache_ttl: "6m"
    safety_margin: "30s"
    max_concurrent_slots: 4
    minhash_high_threshold: 0.9
    minhash_mid_threshold: 0.4
    actr_decay: 0.45
    account_override: "fast-memory"
`
	if err := os.WriteFile(path, []byte(overrideYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadLimits(path)
	if err != nil {
		t.Fatalf("LoadLimits override: %v", err)
	}
	got := loaded.WithDefaults().MemoryConsolidation.ToDTO()
	if !got.Enabled ||
		got.IdleCooldown != 120*time.Second ||
		got.CacheTTL != 6*time.Minute ||
		got.SafetyMargin != 30*time.Second ||
		got.MaxConcurrentSlots != 4 ||
		got.MinHashHighThreshold != 0.9 ||
		got.MinHashMidThreshold != 0.4 ||
		got.ACTRDecay != 0.45 ||
		got.AccountOverride != "fast-memory" {
		t.Fatalf("unexpected override DTO = %+v", got)
	}
}

func TestMemoryConsolidationValidationRejectsInvalidConfig(t *testing.T) {
	invalidCases := []struct {
		name    string
		content string
	}{
		{"非法 idle_cooldown", "limits:\n  memory_consolidation:\n    idle_cooldown: \"not-a-dur\"\n"},
		{"负数 idle_cooldown", "limits:\n  memory_consolidation:\n    idle_cooldown: \"-5s\"\n"},
		{"零 cache_ttl", "limits:\n  memory_consolidation:\n    cache_ttl: \"0s\"\n"},
		{"safety_margin >= cache_ttl", "limits:\n  memory_consolidation:\n    cache_ttl: \"60s\"\n    safety_margin: \"60s\"\n"},
		{"负数 max_concurrent_slots", "limits:\n  memory_consolidation:\n    max_concurrent_slots: -1\n"},
		{"mid > high threshold", "limits:\n  memory_consolidation:\n    minhash_mid_threshold: 0.9\n    minhash_high_threshold: 0.8\n"},
		{"actr_decay >= 1", "limits:\n  memory_consolidation:\n    actr_decay: 1.0\n"},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "invalid.yaml")
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadLimits(path); err == nil {
				t.Fatalf("%s: expected error, got nil", tc.name)
			}
		})
	}
}

func TestDreamBackwardCompatibilityAndDeprecationWarning(t *testing.T) {
	if (DreamLimits{}).IsConfigured() {
		t.Fatal("zero DreamLimits must not report IsConfigured")
	}
	if msg := (DreamLimits{}).DeprecationWarning(); msg != "" {
		t.Fatalf("zero DreamLimits warning = %q, want empty", msg)
	}
	if warnings := DefaultLimits().DeprecationWarnings(); len(warnings) != 0 {
		t.Fatalf("DefaultLimits().DeprecationWarnings() = %v, want empty", warnings)
	}

	path := filepath.Join(t.TempDir(), "legacy-dream.yaml")
	legacyYAML := `limits:
  dream:
    enabled: true
    cooldown: "12h"
    min_sessions: 3
`
	if err := os.WriteFile(path, []byte(legacyYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadLimits(path)
	if err != nil {
		t.Fatalf("LoadLimits legacy dream: %v", err)
	}
	if !loaded.Dream.Enabled || loaded.Dream.Cooldown != "12h" || loaded.Dream.MinSessions != 3 {
		t.Fatalf("legacy dream unmarshal failed: %+v", loaded.Dream)
	}
	if !loaded.Dream.IsConfigured() {
		t.Fatal("configured DreamLimits must report IsConfigured")
	}
	warning := loaded.Dream.DeprecationWarning()
	if !strings.Contains(warning, "limits.dream") || !strings.Contains(warning, "limits.memory_consolidation") {
		t.Fatalf("unexpected deprecation warning: %q", warning)
	}
	warnings := loaded.DeprecationWarnings()
	if len(warnings) != 1 || warnings[0] != warning {
		t.Fatalf("DeprecationWarnings() = %v, want [%q]", warnings, warning)
	}
}
