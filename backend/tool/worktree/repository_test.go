package worktree

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureRepositorySkipsHeavyEnvDirsAndCreatesHead(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{
		"README.md",
		filepath.Join(".venv-test", "lib", "huge.py"),
		filepath.Join("backups", "dump.sql"),
		filepath.Join("node_modules", "pkg", "index.js"),
	} {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := EnsureRepository(root); err != nil {
		t.Fatalf("EnsureRepository: %v", err)
	}
	head, err := GitRunner(root, "rev-parse", "--verify", "HEAD")
	if err != nil || strings.TrimSpace(head) == "" {
		t.Fatalf("expected valid HEAD, got %q err=%v", head, err)
	}
	files, err := GitRunner(root, "ls-files")
	if err != nil {
		t.Fatalf("ls-files: %v", err)
	}
	if !strings.Contains(files, "README.md") {
		t.Fatalf("expected README.md in baseline commit, got %q", files)
	}
	for _, excluded := range []string{".venv-test", "backups", "node_modules"} {
		if strings.Contains(files, excluded) {
			t.Fatalf("expected %s to be excluded from baseline staging, got %q", excluded, files)
		}
	}
}
