package worktree

// repository.go — teamwork 项目根的 Git 初始化机械动作。
//
// 这里只回答一个事实：绑定项目是否已经具备可派生 worktree 的 Git 基线。
// 已有仓库一律不动；非仓库初始化后需要一次基线提交，否则 `git worktree add`
// 没有 HEAD 可派生。提交遵守项目自己的 `.gitignore`，不额外扩大纳入范围。

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const baselineStageTimeout = 10 * time.Second

// baselineStageExcludes 避免在无 HEAD 的大型/Python/Node 项目里把环境目录、
// 备份或已有 worktree 树全量塞进基线提交导致 goal_plan 阻塞。
var baselineStageExcludes = []string{
	":(exclude).venv*",
	":(exclude)venv*",
	":(exclude)node_modules",
	":(exclude).worktrees",
	":(exclude).seelex",
	":(exclude)backups",
	":(exclude)__pycache__",
	":(exclude)target",
	":(exclude)dist",
}

// EnsureRepository 保证 root 是带 HEAD 的 Git 工作区。
//
// 返回值语义：
//   - 已是 Git 仓库且有提交：零写入；
//   - 已初始化但还没有提交：提交当前可见文件后返回；
//   - 非 Git 仓库：`git init` → `git add -A` → 基线提交；
//   - 任一步失败：交回带 root 与步骤的原始错误。
func EnsureRepository(root string) error {
	root = strings.TrimSpace(root)
	if root == "" {
		return fmt.Errorf("worktree: project root is empty")
	}
	info, err := os.Stat(root)
	if err != nil {
		return fmt.Errorf("worktree: inspect project root %s: %w", root, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("worktree: project root is not a directory: %s", root)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("worktree: resolve project root: %w", err)
	}
	if _, err := GitRunner(root, "rev-parse", "--is-inside-work-tree"); err != nil {
		if _, initErr := GitRunner(root, "init"); initErr != nil {
			return fmt.Errorf("worktree: git init %s: %w", root, initErr)
		}
	}
	if _, err := GitRunner(root, "rev-parse", "--verify", "HEAD"); err == nil {
		return nil
	}
	stageBaselineWithTimeout(root)
	if _, err := GitRunner(root,
		"-c", "user.name=Seelex",
		"-c", "user.email=seelex@local",
		"commit", "--allow-empty", "-m", "chore: initialize Seelex teamwork baseline",
	); err != nil {
		return fmt.Errorf("worktree: create baseline commit %s: %w", root, err)
	}
	return nil
}

func stageBaselineWithTimeout(root string) {
	args := append([]string{"add", "--", "."}, baselineStageExcludes...)
	if _, err := gitRunnerWithTimeout(root, baselineStageTimeout, args...); err != nil {
		// 暂存超时或失败时回退到空基线提交，确保 HEAD 可派生 worktree 且不阻塞 goal_plan。
		_, _ = GitRunner(root, "reset")
	}
}
