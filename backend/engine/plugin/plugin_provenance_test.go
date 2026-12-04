package plugin

import (
	"crypto/sha256"
	"encoding/hex"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

func repoPluginsDir(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve caller")
	}
	repoRoot := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(thisFile))))
	return filepath.Join(repoRoot, "plugins")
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

func TestEveryVendoredSkillHasProvenanceAndAllowedLicense(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	pluginsRoot := repoPluginsDir(t)
	domainPlugins := []string{
		"product", "software-engineering", "design-studio",
		"academic-writing", "video-studio", "teaching", "prompt-studio",
	}
	for _, name := range domainPlugins {
		provPath := filepath.Join(pluginsRoot, name, "PROVENANCE.md")
		raw, err := os.ReadFile(provPath)
		if err != nil {
			t.Errorf("domain plugin %q missing PROVENANCE.md: %v", name, err)
			continue
		}
		rows := parseProvenanceTable(string(raw))
		entries, err := os.ReadDir(filepath.Join(pluginsRoot, name))
		if err != nil {
			t.Fatalf("read plugin dir %s: %v", name, err)
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			skillFile := filepath.Join(pluginsRoot, name, entry.Name(), "SKILL.md")
			skillBytes, err := os.ReadFile(skillFile)
			if err != nil {
				continue
			}
			row, ok := rows[entry.Name()]
			if !ok {
				t.Errorf("%s: missing PROVENANCE.md row", skillFile)
				continue
			}
			sum := sha256.Sum256(skillBytes)
			if got := hex.EncodeToString(sum[:]); row.sha256 != "" && row.sha256 != got {
				t.Errorf("%s: sha256 mismatch: recorded=%s actual=%s", skillFile, row.sha256, got)
			}
			if row.redistributable && !allowedVendoredLicenses[row.license] {
				t.Errorf("%s: license %q not in allowlist", skillFile, row.license)
			}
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
	upstream        string
	commit          string
	license         string
	sha256          string
	redistributable bool
}

func parseProvenanceTable(text string) map[string]provenanceRow {
	out := make(map[string]provenanceRow)
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "|") || strings.HasPrefix(trimmed, "|---") || strings.HasPrefix(trimmed, "| skill ") {
			continue
		}
		parts := strings.Split(strings.Trim(trimmed, "|"), "|")
		if len(parts) < 6 {
			continue
		}
		skill := strings.TrimSpace(parts[0])
		out[skill] = provenanceRow{
			upstream:        strings.TrimSpace(parts[1]),
			commit:          strings.TrimSpace(parts[2]),
			license:         strings.TrimSpace(parts[3]),
			sha256:          strings.TrimSpace(parts[4]),
			redistributable: strings.EqualFold(strings.TrimSpace(parts[5]), "true"),
		}
	}
	return out
}
