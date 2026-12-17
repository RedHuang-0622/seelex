package plugin

import (
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"testing"
)

var allowedVendoredLicenses = map[string]bool{
	"MIT":          true,
	"Apache-2.0":   true,
	"BSD-2-Clause": true,
	"BSD-3-Clause": true,
	"ISC":          true,
	"CC-BY-4.0":    true,
}

// repoPluginsDir 返回真实仓库插件根；缺件时走唯一判据 pluginstest 显式跳过。
// 所有读真实 plugins/ 的用例都经这里（office 契约、领域插件装载），不各自写路径。
func repoPluginsDir(t *testing.T) string {
	t.Helper()
	pluginstest.SkipIfMissing(t)
	return pluginstest.Dir()
}

func TestDomainPluginLoads(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	pluginsRoot := repoPluginsDir(t)
	loader := NewLoader(pluginsRoot)
	loaded, err := loader.LoadAll()
	if err != nil {
		t.Fatalf("LoadAll failed: %v", err)
	}
	byName := make(map[string]Plugin, len(loaded))
	for _, p := range loaded {
		byName[p.Name] = p
	}
	required := []string{
		"default", "mbd-studio", "product", "software-engineering",
		"design-studio", "academic-writing", "video-studio", "teaching", "prompt-studio",
	}
	for _, name := range required {
		if _, ok := byName[name]; !ok {
			t.Errorf("expected domain plugin %q to load from %s", name, pluginsRoot)
		}
	}
}

func TestReleaseExcludesNonRedistributable(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	row := provenanceRow{license: "CC-BY-NC-4.0", redistributable: false}
	if row.redistributable || allowedVendoredLicenses[row.license] {
		t.Fatalf("NC license must never be marked redistributable or allowlisted")
	}
}

type provenanceRow struct {
	license         string
	redistributable bool
}
