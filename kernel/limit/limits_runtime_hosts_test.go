package limit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeRuntimeYAML 把一段 limits YAML 落到临时文件（只给 runtime 块的解析测试用）。
func writeRuntimeYAML(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "seelex.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestRuntimeHostsFactoryDefaults 钉住 D13 的两个出厂值（4 / 15）以及
// "零值 = 未配置 → 默认"这条读法：消费方不得直接读字段。
func TestRuntimeHostsFactoryDefaults(t *testing.T) {
	def := DefaultLimits()
	if def.Runtime.MaxLiveHosts != DefaultMaxLiveHosts {
		t.Fatalf("出厂 max_live_hosts = %d, want %d", def.Runtime.MaxLiveHosts, DefaultMaxLiveHosts)
	}
	if DefaultMaxLiveHosts != 4 {
		t.Fatalf("DefaultMaxLiveHosts = %d, want 4（D13 出厂值）", DefaultMaxLiveHosts)
	}
	if def.Runtime.MaxIdleMinutes != DefaultMaxIdleMinutes {
		t.Fatalf("出厂 max_idle_minutes = %d, want %d", def.Runtime.MaxIdleMinutes, DefaultMaxIdleMinutes)
	}
	if DefaultMaxIdleMinutes != 15 {
		t.Fatalf("DefaultMaxIdleMinutes = %d, want 15（D13 出厂值）", DefaultMaxIdleMinutes)
	}
	// 整块缺失 = 零值结构：WithDefaults 补齐两个数值，但不把多进程抬成 true。
	filled := Limits{}.WithDefaults()
	if filled.Runtime.MaxLiveHosts != DefaultMaxLiveHosts {
		t.Fatalf("WithDefaults().runtime.max_live_hosts = %d, want %d", filled.Runtime.MaxLiveHosts, DefaultMaxLiveHosts)
	}
	if filled.Runtime.MaxIdleMinutes != DefaultMaxIdleMinutes {
		t.Fatalf("WithDefaults().runtime.max_idle_minutes = %d, want %d", filled.Runtime.MaxIdleMinutes, DefaultMaxIdleMinutes)
	}
	if filled.Runtime.AllowMultiProcess {
		t.Fatal("WithDefaults 不得把 allow_multi_process 抬成 true（多进程是知情选择）")
	}
	// 零值结构直接读也必须拿到出厂值（唯一读法）。
	var zero RuntimeLimits
	if zero.MaxLiveHostsOrDefault() != DefaultMaxLiveHosts || zero.MaxIdleMinutesOrDefault() != DefaultMaxIdleMinutes {
		t.Fatalf("零值 RuntimeLimits 的读法 = %d/%d, want %d/%d",
			zero.MaxLiveHostsOrDefault(), zero.MaxIdleMinutesOrDefault(),
			DefaultMaxLiveHosts, DefaultMaxIdleMinutes)
	}
}

// TestLoadLimitsRuntimeHosts 钉住两个键的解析：显式值优先、缺失留零（由
// WithDefaults 补默认），并且不与 allow_multi_process 互相影响。
func TestLoadLimitsRuntimeHosts(t *testing.T) {
	loaded, err := LoadLimits(writeRuntimeYAML(t, "limits:\n  runtime:\n    max_live_hosts: 6\n    max_idle_minutes: 30\n"))
	if err != nil {
		t.Fatalf("LoadLimits: %v", err)
	}
	if loaded.Runtime.MaxLiveHosts != 6 || loaded.Runtime.MaxIdleMinutes != 30 {
		t.Fatalf("显式值读成 %d/%d, want 6/30", loaded.Runtime.MaxLiveHosts, loaded.Runtime.MaxIdleMinutes)
	}
	if got := loaded.WithDefaults().Runtime; got.MaxLiveHosts != 6 || got.MaxIdleMinutes != 30 {
		t.Fatalf("WithDefaults 不得覆盖显式值：%d/%d", got.MaxLiveHosts, got.MaxIdleMinutes)
	}

	// 只写一个键：另一个留 0，由 WithDefaults 补默认（不做互相推演）。
	loaded, err = LoadLimits(writeRuntimeYAML(t, "limits:\n  runtime:\n    max_live_hosts: 2\n"))
	if err != nil {
		t.Fatalf("LoadLimits(partial): %v", err)
	}
	effective := loaded.WithDefaults().Runtime
	if effective.MaxLiveHosts != 2 || effective.MaxIdleMinutes != DefaultMaxIdleMinutes {
		t.Fatalf("部分配置生效值 = %d/%d, want 2/%d", effective.MaxLiveHosts, effective.MaxIdleMinutes, DefaultMaxIdleMinutes)
	}

	// 整块缺失 = 零值（不是 0 生效值），WithDefaults 后才变 4/15。
	loaded, err = LoadLimits(writeRuntimeYAML(t, "limits:\n  team:\n    max_teammates: 4\n"))
	if err != nil {
		t.Fatalf("LoadLimits(absent): %v", err)
	}
	if loaded.Runtime.MaxLiveHosts != 0 || loaded.Runtime.MaxIdleMinutes != 0 {
		t.Fatalf("runtime 块缺失必须留零（等默认），got %d/%d", loaded.Runtime.MaxLiveHosts, loaded.Runtime.MaxIdleMinutes)
	}
	if effective := loaded.WithDefaults().Runtime; effective.MaxLiveHosts != DefaultMaxLiveHosts || effective.MaxIdleMinutes != DefaultMaxIdleMinutes {
		t.Fatalf("缺失块的生效值 = %d/%d, want %d/%d",
			effective.MaxLiveHosts, effective.MaxIdleMinutes, DefaultMaxLiveHosts, DefaultMaxIdleMinutes)
	}
}

// TestRuntimeHostsBoundaries 钉住 0 / 负数 / 超大的行为：
//   - 0 = 未配置 → 合法（走默认），不报错；
//   - 负数 = 配置错误 → 显式报错（既不是"无限"也不是"禁用"）；
//   - 超大 = 越界 → 显式报错（不静默夹取，否则"我写了 999"看不出来）；
//   - 边界值 1 / 64 / 1 / 1440 合法。
func TestRuntimeHostsBoundaries(t *testing.T) {
	valid := []RuntimeLimits{
		{},
		{MaxLiveHosts: MaxLiveHostsMin, MaxIdleMinutes: MaxIdleMinutesMin},
		{MaxLiveHosts: MaxLiveHostsMax, MaxIdleMinutes: MaxIdleMinutesMax},
	}
	for _, limits := range valid {
		if err := ValidateRuntimeLimits(limits); err != nil {
			t.Fatalf("ValidateRuntimeLimits(%d/%d) = %v, want nil", limits.MaxLiveHosts, limits.MaxIdleMinutes, err)
		}
	}

	invalid := []struct {
		limits RuntimeLimits
		key    string
	}{
		{RuntimeLimits{MaxLiveHosts: -1}, "max_live_hosts"},
		{RuntimeLimits{MaxLiveHosts: MaxLiveHostsMax + 1}, "max_live_hosts"},
		{RuntimeLimits{MaxIdleMinutes: -1}, "max_idle_minutes"},
		{RuntimeLimits{MaxIdleMinutes: MaxIdleMinutesMax + 1}, "max_idle_minutes"},
	}
	for _, item := range invalid {
		err := ValidateRuntimeLimits(item.limits)
		if err == nil {
			t.Fatalf("ValidateRuntimeLimits(%d/%d) 必须报错", item.limits.MaxLiveHosts, item.limits.MaxIdleMinutes)
		}
		if !strings.Contains(err.Error(), item.key) {
			t.Fatalf("报错文案必须点出键名 %q：%v", item.key, err)
		}
	}

	// 同一个判据必须从 LoadLimits 冒出来（配置写错要挡在启动期，不是运行期）。
	for _, body := range []string{
		"limits:\n  runtime:\n    max_live_hosts: -1\n",
		"limits:\n  runtime:\n    max_live_hosts: 999\n",
		"limits:\n  runtime:\n    max_idle_minutes: -5\n",
		"limits:\n  runtime:\n    max_idle_minutes: 99999\n",
	} {
		if _, err := LoadLimits(writeRuntimeYAML(t, body)); err == nil {
			t.Fatalf("LoadLimits(%q) 必须报错", strings.TrimSpace(body))
		}
	}
}

// TestShippedConfigRuntimeHostEffective 钉住出厂档的生效值：config/seelex.yaml
// 即使不写这两个键，生效值也必须是 4 / 15。
func TestShippedConfigRuntimeHostEffective(t *testing.T) {
	loaded, err := LoadLimits(filepath.Join("..", "..", "config", "seelex.yaml"))
	if err != nil {
		t.Fatalf("LoadLimits(shipped): %v", err)
	}
	effective := loaded.WithDefaults().Runtime
	if effective.MaxLiveHosts != DefaultMaxLiveHosts {
		t.Fatalf("出厂档生效 max_live_hosts = %d, want %d", effective.MaxLiveHosts, DefaultMaxLiveHosts)
	}
	if effective.MaxIdleMinutes != DefaultMaxIdleMinutes {
		t.Fatalf("出厂档生效 max_idle_minutes = %d, want %d", effective.MaxIdleMinutes, DefaultMaxIdleMinutes)
	}
}
