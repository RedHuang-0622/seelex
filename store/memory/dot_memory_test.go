package memory

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDotMemoryIsolatedFromProject —— D4（存储层）：
// ScopeDot 落在 <dataRoot>/dots/<dot_id>/dots_memory/，与 project/global 完全隔离。
func TestDotMemoryIsolatedFromProject(t *testing.T) {
	dataRoot := t.TempDir()
	projectBase := filepath.Join(t.TempDir(), ".seelex")
	dotBase := DotBaseDir(dataRoot, "dot-alpha")

	if _, err := Apply(dotBase, Change{
		Scope: ScopeDot, ID: "dot-secret", Action: ActionAdd,
		Title: "dot 专属记忆", Body: "只在 dot-alpha 对话里可见",
	}); err != nil {
		t.Fatalf("Apply(dot): %v", err)
	}
	if _, err := Apply(projectBase, Change{
		Scope: ScopeProject, ID: "proj-fact", Action: ActionAdd,
		Title: "项目记忆", Body: "只在项目任务会话里可见",
	}); err != nil {
		t.Fatalf("Apply(project): %v", err)
	}

	wantLedger := filepath.Join(dataRoot, "dots", "dot-alpha", "dots_memory", LedgerFile)
	if _, err := os.Stat(wantLedger); err != nil {
		t.Fatalf("dot 记忆必须落在 dots/<id>/dots_memory/%s: %v", LedgerFile, err)
	}

	dotState, err := Load(dotBase, ScopeDot)
	if err != nil || len(dotState.Entries) != 1 || dotState.Entries[0].ID != "dot-secret" {
		t.Fatalf("Load(dot) = %+v err=%v", dotState, err)
	}
	projState, err := Load(projectBase, ScopeProject)
	if err != nil || len(projState.Entries) != 1 || projState.Entries[0].ID != "proj-fact" {
		t.Fatalf("Load(project) = %+v err=%v", projState, err)
	}
}
