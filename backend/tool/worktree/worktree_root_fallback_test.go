package worktree

// worktree_root_fallback_test.go —— 会话根不是 git 仓库时的两级解析判据。
//
// 事故形状（2026-11-03）：会话根解析到 GUI 的 dev 打包目录（没有 `.git`、也不在
// 任何仓库工作树里），`isGitRepository` 判死，于是**该会话的全部派活**都报
// `worktree_not_git_repository`——worktree 建不出来 → teammate 只能挤主工作区 →
// 并行能力整体失效，而错误文本里连"哪个目录"都没有。
//
// 本文件固定三件事：
//  1. 会话根不是仓库、进程根是 → 退到进程根（能建现场总比全线失败好）；
//  2. 会话根就是仓库 → 原样用它（不许被进程根劫走）；
//  3. 两级都不是仓库 → 报错带上**原始会话根**（诊断靠这一格）。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// rootAwareGit 是按**root** 区分的假 git：worktree 包里原有的 fakeGit 只按 args
// 记账，分不出"这个命令是在哪个根上跑的"，而本文件的判据恰恰是"根选对了没有"。
type rootAwareGit struct {
	repos map[string]bool
	calls []string
}

func newRootAwareGit(repos ...string) *rootAwareGit {
	git := &rootAwareGit{repos: map[string]bool{}}
	for _, repo := range repos {
		git.repos[filepath.Clean(repo)] = true
	}
	return git
}

func (g *rootAwareGit) run(root string, args ...string) (string, error) {
	key := strings.Join(args, " ")
	g.calls = append(g.calls, filepath.Clean(root)+"|"+key)
	if !g.repos[filepath.Clean(root)] {
		return "", &gitTestErr{}
	}
	switch key {
	case "rev-parse --abbrev-ref HEAD":
		return "main", nil
	case "rev-parse HEAD":
		return "abc123", nil
	}
	return "", nil
}

// newRootedManager 造一个"会话根与进程根可以不同"的管理器（git 由 rootAwareGit 顶替）。
func newRootedManager(t *testing.T, sessionRoot, processRoot string, git *rootAwareGit) *WorktreeManager {
	t.Helper()
	mgr := NewWorktreeManager(WorktreeManagerDeps{
		Root:    func() string { return processRoot },
		RootFor: func(string) string { return sessionRoot },
	})
	mgr.git = git.run
	return mgr
}

func mustMkdir(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("建目录 %s: %v", path, err)
	}
	return path
}

// TestRootForFallsBackToProcessRootWhenSessionRootIsNotRepo —— 第 1 条。
func TestRootForFallsBackToProcessRootWhenSessionRootIsNotRepo(t *testing.T) {
	sessionRoot := mustMkdir(t, filepath.Join(t.TempDir(), "gui-dev-package"))
	processRoot := mustMkdir(t, filepath.Join(t.TempDir(), "repo"))
	mgr := newRootedManager(t, sessionRoot, processRoot, newRootAwareGit(processRoot))

	if got := mgr.rootFor("sess"); filepath.Clean(got) != filepath.Clean(processRoot) {
		t.Fatalf("会话根不是仓库时必须退到进程根：got %q want %q", got, processRoot)
	}
	// 回退之后真能建现场：判据不是"算出了一个字符串"，而是 beginScene 走得通。
	if _, err := mgr.BeginNamedStrict("wi-root-fallback"); err != nil {
		t.Fatalf("回退后建现场应当成功: %v", err)
	}
}

// TestRootForKeepsSessionRootWhenItIsRepo —— 第 2 条：会话根本身是仓库时不许被劫走。
func TestRootForKeepsSessionRootWhenItIsRepo(t *testing.T) {
	sessionRoot := mustMkdir(t, filepath.Join(t.TempDir(), "session-repo"))
	processRoot := mustMkdir(t, filepath.Join(t.TempDir(), "another-repo"))
	mgr := newRootedManager(t, sessionRoot, processRoot, newRootAwareGit(sessionRoot, processRoot))

	if got := mgr.rootFor("sess"); filepath.Clean(got) != filepath.Clean(sessionRoot) {
		t.Fatalf("会话根是仓库时必须原样使用：got %q want %q", got, sessionRoot)
	}
}

// TestRootForReportsOriginalRootWhenNeitherIsRepo —— 第 3 条：报错带上被拒的路径。
func TestRootForReportsOriginalRootWhenNeitherIsRepo(t *testing.T) {
	sessionRoot := mustMkdir(t, filepath.Join(t.TempDir(), "gui-dev-package"))
	processRoot := mustMkdir(t, filepath.Join(t.TempDir(), "dead-root"))
	mgr := newRootedManager(t, sessionRoot, processRoot, newRootAwareGit())

	_, err := mgr.BeginNamedStrict("wi-no-repo")
	if err == nil {
		t.Fatal("两级都不是仓库时必须显式失败，不许返回 nil 现场")
	}
	target := "project root is not a git repository: " + sessionRoot
	if !strings.Contains(err.Error(), target) {
		t.Fatalf("报错必须带上被拒的根源路径（%q），实际: %v", target, err)
	}
}
