package test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoSecondProfileResolver ensures backend/engine/agentprofile remains the
// single Agent Profile parser/registry in the repository.
func TestNoSecondProfileResolver(t *testing.T) {
	root := repoRootFromTest(t)
	var matches []string
	for _, dir := range []string{"application", "backend", "boot", "internal"} {
		_ = filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			if strings.Contains(string(raw), "func ParseProfile(") {
				rel, _ := filepath.Rel(root, path)
				matches = append(matches, filepath.ToSlash(rel))
			}
			return nil
		})
	}
	if len(matches) != 1 || matches[0] != "backend/engine/agentprofile/loader.go" {
		t.Fatalf("expected exactly one ParseProfile implementation in backend/engine/agentprofile/loader.go, got %v", matches)
	}
}

// TestSingleDispatchPortDefinition ensures contract.DispatchPort is defined once.
func TestSingleDispatchPortDefinition(t *testing.T) {
	root := repoRootFromTest(t)
	var matches []string
	for _, dir := range []string{"contract", "application", "backend", "boot", "internal"} {
		_ = filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			if strings.Contains(string(raw), "type DispatchPort interface") {
				rel, _ := filepath.Rel(root, path)
				matches = append(matches, filepath.ToSlash(rel))
			}
			return nil
		})
	}
	if len(matches) != 1 || matches[0] != "contract/dispatch.go" {
		t.Fatalf("expected exactly one DispatchPort interface in contract/dispatch.go, got %v", matches)
	}
}

// TestNoTeamToolAliases enforces M8 retirement: zero team_* tools may remain
// registered anywhere in the repository.
func TestNoTeamToolAliases(t *testing.T) {
	registered, _, _ := scanToolRegistrations(t, ".")
	var legacy []string
	for name := range registered {
		if strings.HasPrefix(name, "team_") {
			legacy = append(legacy, name)
		}
	}
	if len(legacy) > 0 {
		t.Fatalf("retired team_* tool aliases must not be registered: %v", legacy)
	}
}
