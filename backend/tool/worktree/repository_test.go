package worktree

import (
	"errors"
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

// TestEnsureRepositoryRefusesToInitializeOverNestedRepository 钉住 2026-11-25 事故第一条：
// 工作区根还不是仓库、而它下面已经有一个仓库时，不得在工作区根再造第二个仓库。
//
// 事故形（G:\Project\fashMaker 实测）：工作区根下有真仓库 `FashMaker\`；在根上 `git init`
// 之后再 `git add`，73,070 个虚拟环境文件（705MB）连带 `private_key.pem`、`fashmaker.db`
// 全被吃进基线提交，`goal_plan` 同步等这次提交，卡了 20 分钟。
func TestEnsureRepositoryRefusesToInitializeOverNestedRepository(t *testing.T) {
	outer := t.TempDir()
	inner := filepath.Join(outer, "FashMaker")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := GitRunner(inner, "init"); err != nil {
		t.Fatalf("git init nested repository: %v", err)
	}
	venv := filepath.Join(outer, ".venv-test", "lib")
	if err := os.MkdirAll(venv, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(venv, "huge.py"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := EnsureRepository(outer)
	if err == nil {
		t.Fatalf("工作区根下面已有仓库时，必须拒绝在这里再初始化一个仓库")
	}
	if !errors.Is(err, ErrRepositoryRootMismatch) {
		t.Fatalf("必须是 ErrRepositoryRootMismatch，实际: %v", err)
	}
	if !strings.Contains(err.Error(), inner) {
		t.Fatalf("错误必须点名真正的仓库 %s，实际: %v", inner, err)
	}
	if _, statErr := os.Stat(filepath.Join(outer, ".git")); statErr == nil {
		t.Fatalf("工作区根不得被初始化成 Git 仓库（错根认领），实际创建了 %s", filepath.Join(outer, ".git"))
	}
}

// TestEnsureRepositoryLeavesTrulyEmptyBaselineWhenStagingIsRefused 钉住事故第二、三条：
// 暂存没做成时，被 `--allow-empty` 提交的必须是**真空树**，不许是尚留在索引里的半成品。
//
// 事故形：暂存超时后兜底写的 `git reset` 在 HEAD 不存在时直接失败
// （fatal: Failed to resolve 'HEAD'），于是旧索引原样留给了 `commit --allow-empty`，
// 73,070 个文件就是这样变成"空基线"的。
func TestEnsureRepositoryLeavesTrulyEmptyBaselineWhenStagingIsRefused(t *testing.T) {
	restore := baselineStageFileBudget
	baselineStageFileBudget = 1
	defer func() { baselineStageFileBudget = restore }()

	root := t.TempDir()
	writeTestFiles(t, root, "a.txt", "b.txt")

	err := EnsureRepository(root)
	if !errors.Is(err, ErrBaselineIncomplete) {
		t.Fatalf("必须是 ErrBaselineIncomplete（空基线但仍可派工），实际: %v", err)
	}
	if _, headErr := GitRunner(root, "rev-parse", "--verify", "HEAD"); headErr != nil {
		t.Fatalf("HEAD 必须存在（worktree add 要派生）: %v", headErr)
	}
	tree, treeErr := GitRunner(root, "ls-tree", "--name-only", "HEAD")
	if treeErr != nil {
		t.Fatalf("ls-tree: %v", treeErr)
	}
	if strings.TrimSpace(tree) != "" {
		t.Fatalf("基线必须是空树（索引里的 2 个文件不许被提交），实际: %q", tree)
	}
	indexed, indexErr := GitRunner(root, "ls-files")
	if indexErr != nil {
		t.Fatalf("ls-files: %v", indexErr)
	}
	if strings.TrimSpace(indexed) != "" {
		t.Fatalf("索引必须被清空（read-tree --empty），实际: %q", indexed)
	}
}

// TestEnsureRepositoryRecoversOnceStagingFitsTheBudget 钉住"空基线不是终态"：
// 上一次没纳管，下一次（例如补了 .gitignore、目录变小）必须把文件真正纳管进基线，
// 而不是一辈子停在空基线上、让派出去的现场永远是空目录。
func TestEnsureRepositoryRecoversOnceStagingFitsTheBudget(t *testing.T) {
	restore := baselineStageFileBudget
	baselineStageFileBudget = 1
	defer func() { baselineStageFileBudget = restore }()

	root := t.TempDir()
	writeTestFiles(t, root, "a.txt", "b.txt")
	if err := EnsureRepository(root); !errors.Is(err, ErrBaselineIncomplete) {
		t.Fatalf("第一次必须交回 ErrBaselineIncomplete，实际: %v", err)
	}

	baselineStageFileBudget = restore
	if err := EnsureRepository(root); err != nil {
		t.Fatalf("第二次（预算足够）必须成功纳管: %v", err)
	}
	tree, err := GitRunner(root, "ls-tree", "--name-only", "HEAD")
	if err != nil {
		t.Fatalf("ls-tree: %v", err)
	}
	if !strings.Contains(tree, "a.txt") || !strings.Contains(tree, "b.txt") {
		t.Fatalf("自我修复后基线必须含项目文件，实际: %q", tree)
	}
}

// TestEnsureRepositorySecondCallIsZeroWrite 钉住"已有完整基线一律不动"：
// 第二次调用不得再造提交，也不得改动 HEAD。
func TestEnsureRepositorySecondCallIsZeroWrite(t *testing.T) {
	root := t.TempDir()
	writeTestFiles(t, root, "README.md")
	if err := EnsureRepository(root); err != nil {
		t.Fatalf("首次: %v", err)
	}
	before, err := GitRunner(root, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if err := EnsureRepository(root); err != nil {
		t.Fatalf("二次: %v", err)
	}
	after, err := GitRunner(root, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(before) != strings.TrimSpace(after) {
		t.Fatalf("已有完整基线时不得改 HEAD：before=%s after=%s", before, after)
	}
}

func writeTestFiles(t *testing.T, root string, names ...string) {
	t.Helper()
	for _, name := range names {
		full := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
