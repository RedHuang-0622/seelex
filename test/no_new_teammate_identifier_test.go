package test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestNoNewTeammateIdentifier enforces M1's naming discipline: newly introduced
// unified contract/dispatch/workstream files must not introduce "teammate"
// identifiers (legacy decode/compat lives exclusively in designated compat code).
func TestNoNewTeammateIdentifier(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve caller path")
	}
	repoRoot := filepath.Dir(filepath.Dir(thisFile))
	files := []string{
		filepath.Join(repoRoot, "contract", "dto", "subagent_dispatch.go"),
		filepath.Join(repoRoot, "contract", "dispatch.go"),
		filepath.Join(repoRoot, "application", "workstream", "dispatcher.go"),
		filepath.Join(repoRoot, "internal", "host", "workstream_ports.go"),
		filepath.Join(repoRoot, "backend", "engine", "agentprofile", "loader.go"),
		filepath.Join(repoRoot, "backend", "engine", "agentprofile", "registry.go"),
		filepath.Join(repoRoot, "backend", "engine", "agentprofile", "tools.go"),
	}
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if strings.Contains(strings.ToLower(string(raw)), "teammate") {
			t.Fatalf("%s must not contain retired 'teammate' identifier", path)
		}
	}
}
