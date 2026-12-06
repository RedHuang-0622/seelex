package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/engine/skill"
)

func TestManagerReadDocument(t *testing.T) {
	root := t.TempDir()
	pluginDir := filepath.Join(root, "product")
	skillDir := filepath.Join(pluginDir, "feature-forge")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("mkdir skill dir: %v", err)
	}
	pluginMD := "---\nschema_version: 1\nname: product\ndescription: Product plugin\n---\n\n# Product Plugin\n\nBody text.\n"
	readmeMD := "# Product README\n\nOverview.\n"
	skillMD := "---\nname: feature-forge\ndescription: Feature workshop\n---\n\n# Feature Forge\n\nSteps here.\n"

	if err := os.WriteFile(filepath.Join(pluginDir, "plugin.md"), []byte(pluginMD), 0o644); err != nil {
		t.Fatalf("write plugin.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "README.md"), []byte(readmeMD), 0o644); err != nil {
		t.Fatalf("write README.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillMD), 0o644); err != nil {
		t.Fatalf("write SKILL.md: %v", err)
	}

	// 第二个插件不带 README.md，验证缺失时返回 Exists=false 且不报错。
	minimalDir := filepath.Join(root, "minimal")
	if err := os.MkdirAll(minimalDir, 0o755); err != nil {
		t.Fatalf("mkdir minimal: %v", err)
	}
	if err := os.WriteFile(filepath.Join(minimalDir, "plugin.md"), []byte("---\nschema_version: 1\nname: minimal\ndescription: Minimal\n---\n"), 0o644); err != nil {
		t.Fatalf("write minimal plugin.md: %v", err)
	}

	skills := skill.NewRegistry()
	mgr := NewManager(NewLoader(root), &fakeTools{}, nil, skills)
	if err := mgr.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}

	t.Run("plugin.md", func(t *testing.T) {
		doc, err := mgr.ReadDocument("product", DocKindPluginMD, "")
		if err != nil {
			t.Fatalf("ReadDocument plugin_md: %v", err)
		}
		if !doc.Exists || doc.Title != "plugin.md" || doc.Content != pluginMD {
			t.Fatalf("unexpected plugin.md doc: %+v", doc)
		}
	})

	t.Run("README.md present", func(t *testing.T) {
		doc, err := mgr.ReadDocument("product", DocKindReadme, "")
		if err != nil {
			t.Fatalf("ReadDocument readme: %v", err)
		}
		if !doc.Exists || doc.Content != readmeMD {
			t.Fatalf("unexpected README doc: %+v", doc)
		}
	})

	t.Run("README.md missing returns Exists=false without error", func(t *testing.T) {
		doc, err := mgr.ReadDocument("minimal", DocKindReadme, "")
		if err != nil {
			t.Fatalf("ReadDocument missing readme: %v", err)
		}
		if doc.Exists || doc.Content != "" {
			t.Fatalf("expected missing README, got %+v", doc)
		}
	})

	t.Run("SKILL.md", func(t *testing.T) {
		doc, err := mgr.ReadDocument("product", DocKindSkillMD, "feature-forge")
		if err != nil {
			t.Fatalf("ReadDocument skill_md: %v", err)
		}
		if !doc.Exists || doc.Skill != "feature-forge" || doc.Content != skillMD {
			t.Fatalf("unexpected SKILL.md doc: %+v", doc)
		}
	})

	t.Run("errors on unknown plugin, skill, or kind", func(t *testing.T) {
		if _, err := mgr.ReadDocument("missing", DocKindPluginMD, ""); err == nil || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("expected unknown plugin error, got %v", err)
		}
		if _, err := mgr.ReadDocument("product", DocKindSkillMD, "missing-skill"); err == nil || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("expected unknown skill error, got %v", err)
		}
		if _, err := mgr.ReadDocument("product", DocKindSkillMD, ""); err == nil {
			t.Fatalf("expected empty skill name error")
		}
		if _, err := mgr.ReadDocument("product", "bad_kind", ""); err == nil {
			t.Fatalf("expected unknown kind error")
		}
	})
}
