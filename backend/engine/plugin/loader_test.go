package plugin

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestLoaderReadsManifestAndPrivateSkills(t *testing.T) {
	root := t.TempDir()
	pluginRoot := filepath.Join(root, "mechanical")
	mustPluginWrite(t, filepath.Join(pluginRoot, "server.py"), "print('ok')")
	mustPluginWrite(t, filepath.Join(pluginRoot, "draw", "SKILL.md"), "# Draw\n")
	mustPluginWrite(t, filepath.Join(pluginRoot, manifestFile), `---
schema_version: 1
name: mechanical
description: Mechanical design
include: [cad_*]
mcp_servers:
  - name: freecad
    transport: stdio
    command: FreeCADCmd
    args: ["./server.py"]
---
# Mechanical
`)

	plugins, err := NewLoader(root).LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(plugins) != 1 || len(plugins[0].Skills) != 1 || len(plugins[0].MCPServers) != 1 {
		t.Fatalf("unexpected plugin: %#v", plugins)
	}
	wantArg := filepath.Join(pluginRoot, "server.py")
	if plugins[0].MCPServers[0].Args[0] != wantArg {
		t.Fatalf("arg=%q want=%q", plugins[0].MCPServers[0].Args[0], wantArg)
	}
}

func TestLoaderRejectsMismatchedNameAndEscapingPath(t *testing.T) {
	tests := []string{
		"---\nname: other\n---\n# x\n",
		"---\nname: safe\nmcp_servers:\n  - name: bad\n    command: ./x\n    args: [../escape]\n---\n# x\n",
		"---\nname: safe\nmcp_servers:\n  - name: bad\n    command: ./x\n    args: ['..\\escape']\n---\n# x\n",
	}
	for i, content := range tests {
		root := t.TempDir()
		mustPluginWrite(t, filepath.Join(root, "safe", manifestFile), content)
		if _, err := NewLoader(root).LoadAll(); err == nil {
			t.Fatalf("case %d should fail", i)
		}
	}
}

func TestLoaderLookupFallbackDescriptionAndErrors(t *testing.T) {
	root := t.TempDir()
	mustPluginWrite(t, filepath.Join(root, "simple", manifestFile), "---\nschema_version: 1\n---\n# Simple plugin\n")
	loader := NewLoader(root)
	loaded, err := loader.Load("simple")
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Description != "Simple plugin" {
		t.Fatalf("description=%q", loaded.Description)
	}
	if _, err := loader.Load("missing"); err == nil {
		t.Fatal("missing plugin should fail")
	}
	if _, err := loader.Load("../bad"); err == nil {
		t.Fatal("invalid plugin should fail")
	}

	unsupported := t.TempDir()
	mustPluginWrite(t, filepath.Join(unsupported, "future", manifestFile), "---\nschema_version: 2\n---\n# Future\n")
	if _, err := NewLoader(unsupported).LoadAll(); err == nil {
		t.Fatal("future schema should fail")
	}

	duplicate := t.TempDir()
	mustPluginWrite(t, filepath.Join(duplicate, "dup", manifestFile), "---\nmcp_servers:\n  - name: same\n    command: x\n  - name: same\n    command: y\n---\n# Dup\n")
	if _, err := NewLoader(duplicate).LoadAll(); err == nil {
		t.Fatal("duplicate MCP should fail")
	}
}

func TestLoaderParseCacheInvalidatesOnManifestAndSkillChanges(t *testing.T) {
	root := t.TempDir()
	pluginRoot := filepath.Join(root, "alpha")
	manifestPath := filepath.Join(pluginRoot, manifestFile)
	skillPath := filepath.Join(pluginRoot, "s1", "SKILL.md")

	mustPluginWrite(t, manifestPath, "---\nschema_version: 1\nname: alpha\ndescription: v1\ninclude: [read_file]\n---\n# Alpha v1\n")
	mustPluginWrite(t, skillPath, "---\ndescription: skill v1\n---\n# S1\n")

	loader := NewLoader(root)
	p1, err := loader.Load("alpha")
	if err != nil {
		t.Fatal(err)
	}
	p2, err := loader.Load("alpha")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p1, p2) {
		t.Fatalf("cache hit differed from miss:\np1=%#v\np2=%#v", p1, p2)
	}

	// Mutating returned slice must not corrupt cached manifest.
	p2.Include[0] = "mutated"
	p3, err := loader.Load("alpha")
	if err != nil {
		t.Fatal(err)
	}
	if p3.Include[0] != "read_file" {
		t.Fatalf("cached Include was mutated: %#v", p3.Include)
	}

	// Update manifest (same length, bumped mtime) -> must invalidate.
	mustPluginWrite(t, manifestPath, "---\nschema_version: 1\nname: alpha\ndescription: v2\ninclude: [edit_file]\n---\n# Alpha v2\n")
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(manifestPath, future, future); err != nil {
		t.Fatal(err)
	}
	p4, err := loader.Load("alpha")
	if err != nil {
		t.Fatal(err)
	}
	if p4.Description != "v2" || p4.Include[0] != "edit_file" {
		t.Fatalf("manifest cache did not invalidate: %#v", p4)
	}

	// Update nested skill and add a second skill -> must reflect both.
	mustPluginWrite(t, skillPath, "---\ndescription: skill v2\n---\n# S1 v2\n")
	if err := os.Chtimes(skillPath, future, future); err != nil {
		t.Fatal(err)
	}
	mustPluginWrite(t, filepath.Join(pluginRoot, "s2", "SKILL.md"), "---\ndescription: skill two\n---\n# S2\n")
	p5, err := loader.Load("alpha")
	if err != nil {
		t.Fatal(err)
	}
	if len(p5.Skills) != 2 || p5.Skills[0].Description != "skill v2" || p5.Skills[1].Name != "s2" {
		t.Fatalf("plugin skills did not refresh: %#v", p5.Skills)
	}
}

func mustPluginWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
