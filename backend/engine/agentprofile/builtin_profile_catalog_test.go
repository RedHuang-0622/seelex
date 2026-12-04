package agentprofile

import (
	"path/filepath"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/engine/plugin"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
)

func TestEveryBuiltinProfileResolves(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	agentsDir := builtinAgentsDir(t)
	pluginsDir := filepath.Join(filepath.Dir(agentsDir), "plugins")

	reg, err := NewRegistry(agentsDir, "", "")
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	loadedPlugins, err := plugin.NewLoader(pluginsDir).LoadAll()
	if err != nil {
		t.Fatalf("plugin LoadAll: %v", err)
	}
	knownPlugins := make(map[string]bool, len(loadedPlugins))
	for _, p := range loadedPlugins {
		knownPlugins[p.Name] = true
	}

	profiles := reg.List()
	if len(profiles) < 23 {
		t.Fatalf("expected >= 23 builtin profiles (2 baseline + 21 domain), got %d", len(profiles))
	}
	for _, p := range profiles {
		if p.PromptHash == "" {
			t.Errorf("profile %q missing PromptHash", p.ID)
		}
		if len(p.Plugins) == 0 || len(p.Plugins) > 3 {
			t.Errorf("profile %q plugins count %d out of [1..3]: %v", p.ID, len(p.Plugins), p.Plugins)
		}
		for _, plug := range p.Plugins {
			if !knownPlugins[plug] {
				t.Errorf("profile %q references unknown plugin %q", p.ID, plug)
			}
		}
		if p.Kind == KindSubagent {
			resolved, err := reg.ResolveForDispatch(p.ID)
			if err != nil {
				t.Errorf("ResolveForDispatch(%q) failed: %v", p.ID, err)
			}
			if resolved.MaxTurns <= 0 || resolved.MaxLoops <= 0 {
				t.Errorf("subagent profile %q must declare positive max_turns/max_loops, got %d/%d", p.ID, resolved.MaxTurns, resolved.MaxLoops)
			}
		}
	}
}

func TestProfileUpdateChangesPromptHash(t *testing.T) {
	userDir := t.TempDir()
	reg, err := NewRegistry(builtinAgentsDir(t), userDir, "")
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	orig, ok := reg.Get("backend-coding")
	if !ok {
		t.Fatal("missing backend-coding profile")
	}
	modified := orig
	modified.SystemPrompt = orig.SystemPrompt + "\nExtra rule."
	updated, err := reg.Update(modified)
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if updated.PromptHash == orig.PromptHash {
		t.Fatalf("expected PromptHash to change after prompt edit: %q", updated.PromptHash)
	}
}
