package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/engine/skill"
)

func seedPluginSkillCatalog(tb testing.TB, numPlugins, skillsPerPlugin int) (pluginRoot, skillRoot string) {
	tb.Helper()
	base := tb.TempDir()
	pluginRoot = filepath.Join(base, "plugins")
	skillRoot = filepath.Join(base, "skills")
	if err := os.MkdirAll(pluginRoot, 0o755); err != nil {
		tb.Fatal(err)
	}
	if err := os.MkdirAll(skillRoot, 0o755); err != nil {
		tb.Fatal(err)
	}
	body := strings.Repeat("Detailed engineering instruction paragraph for benchmark realism.\n", 60)
	for p := 0; p < numPlugins; p++ {
		pName := fmt.Sprintf("plugin-%02d", p)
		pDir := filepath.Join(pluginRoot, pName)
		if err := os.MkdirAll(pDir, 0o755); err != nil {
			tb.Fatal(err)
		}
		manifest := fmt.Sprintf("---\nschema_version: 1\nname: %s\ndescription: Benchmark plugin %d\ninclude:\n  - read_file\n  - write_file\n---\n# %s\n%s", pName, p, pName, body[:512])
		if err := os.WriteFile(filepath.Join(pDir, "plugin.md"), []byte(manifest), 0o644); err != nil {
			tb.Fatal(err)
		}
		for s := 0; s < skillsPerPlugin; s++ {
			sName := fmt.Sprintf("skill-%02d-%02d", p, s)
			skillMD := fmt.Sprintf("---\ndescription: Benchmark skill %s\n---\n# %s\n%s", sName, sName, body)
			// Put in plugin dir
			psDir := filepath.Join(pDir, sName)
			if err := os.MkdirAll(psDir, 0o755); err != nil {
				tb.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(psDir, "SKILL.md"), []byte(skillMD), 0o644); err != nil {
				tb.Fatal(err)
			}
			// Also put in global skill root
			gsDir := filepath.Join(skillRoot, sName)
			if err := os.MkdirAll(gsDir, 0o755); err != nil {
				tb.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(gsDir, "SKILL.md"), []byte(skillMD), 0o644); err != nil {
				tb.Fatal(err)
			}
		}
	}
	return pluginRoot, skillRoot
}

// TestPluginAndSkillConcurrentRace verifies zero data races during concurrent
// plugin/skill on-demand loading and registry catalog queries.
func TestPluginAndSkillConcurrentRace(t *testing.T) {
	pluginRoot, skillRoot := seedPluginSkillCatalog(t, 12, 4)
	pLoader := NewLoader(filepath.Join(pluginRoot, "missing-override"), pluginRoot)
	sLoader := skill.NewLoader(filepath.Join(skillRoot, "missing-override"), skillRoot)
	reg := skill.NewRegistry()
	if err := reg.AddLoader(sLoader); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				pName := fmt.Sprintf("plugin-%02d", (id+i)%12)
				if _, err := pLoader.Load(pName); err != nil {
					t.Errorf("pLoader.Load(%s): %v", pName, err)
					return
				}
				sName := fmt.Sprintf("skill-%02d-00", (id+i)%12)
				if _, err := sLoader.Load(sName); err != nil {
					t.Errorf("sLoader.Load(%s): %v", sName, err)
					return
				}
				all := reg.All()
				if len(all) != 48 {
					t.Errorf("reg.All() len=%d, want 48", len(all))
					return
				}
			}
		}(g)
	}
	wg.Wait()
}

func BenchmarkPluginSkillCatalog(b *testing.B) {
	pluginRoot, skillRoot := seedPluginSkillCatalog(b, 12, 4)
	pLoader := NewLoader(filepath.Join(pluginRoot, "missing-override"), pluginRoot)
	sLoader := skill.NewLoader(filepath.Join(skillRoot, "missing-override"), skillRoot)
	reg := skill.NewRegistry()
	if err := reg.AddLoader(sLoader); err != nil {
		b.Fatal(err)
	}

	b.Run("plugin_load_by_name", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			p, err := pLoader.Load("plugin-07")
			if err != nil || p.Name != "plugin-07" {
				b.Fatalf("Load failed: %v", err)
			}
		}
	})

	b.Run("skill_load_by_name", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			s, err := sLoader.Load("skill-07-02")
			if err != nil || s.Name != "skill-07-02" {
				b.Fatalf("Load failed: %v", err)
			}
		}
	})

	b.Run("skill_registry_all_48", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			all := reg.All()
			if len(all) != 48 {
				b.Fatalf("len=%d, want 48", len(all))
			}
		}
	})
}
