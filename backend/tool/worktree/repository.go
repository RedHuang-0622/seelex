package worktree

// repository.go — teamwork 项目根的 Git 基线机械动作。
//
// 这里只回答一个事实：绑定项目是否已经具备可派生 worktree 的 Git 基线。
// 已有仓库且已有内容：零写入；非仓库初始化后需要一次基线提交，否则
// `git worktree add` 没有 HEAD 可派生。
//
// 三条判据（2026-11-25 事故后补。事故形：绑定根 G:\Project\fashMaker 下已有真仓库
// FashMaker\，这里在根上 init 了第二个仓库，`git add` 把 73,070 个虚拟环境文件
// （705MB）连 private_key.pem、fashmaker.db 一起提交进基线，随后 git 的自动维护
// 又同步 repack 了 17 分钟，goal_plan 一共卡了 20 分钟）：
//
//  1. **不认错根**：工作区根若还不是仓库、而它下面已经有一个仓库，绝不在这里再造
//     第二个仓库——交回点名真仓库的错误，让调用方去绑真正的仓库。手工在这里
//     `git init` 过则这条不成立（那时根就是仓库，走正常路径），这就是逃生口。
//  2. **空基线必须是真空树**：`git commit --allow-empty` 只表示「树没变也允许提交」，
//     它提交的仍是**索引里现有的东西**。要真空必须先把索引清空，而清空不能依赖 HEAD
//     （首次初始化时 HEAD 还不存在，`git reset` 会 fatal: Failed to resolve 'HEAD'，
//     事故里那 73,070 个文件正是这样留在索引里被提交掉的）。
//  3. **门禁路径不触发自动维护**：`gc.auto` 默认 6700，基线写进大量对象后 `git commit`
//     会同步触发 repack（事故实测 17 分钟）。本条路径上的每条 git 命令都带
//     `-c gc.auto=0 -c maintenance.auto=false`。

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// baselineStageTimeout 是基线暂存的硬上界：goal_plan 是同步路径，不能无限等。
	baselineStageTimeout = 10 * time.Second
	// baselineCommitMessage 是基线提交的固定说明（首次初始化与自我修复都用它）。
	baselineCommitMessage = "chore: initialize Seelex teamwork baseline"
)

// ErrBaselineIncomplete 表示「HEAD 已可派生，但基线提交里没有项目文件」。
//
// 它不是失败：空基线仍然能让 worktree 派生、让计划落盘。但它必须被交回调用方——
// 空基线下派出去的现场是空目录，子代理拿不到源码，静默放过只会把故障推到合并阶段。
var ErrBaselineIncomplete = errors.New("worktree: baseline commit does not contain the project files")

// ErrRepositoryRootMismatch 表示绑定根不是仓库根：根下面已经有别的仓库。
//
// 这一格**不初始化**、也**不落基线**：调用方该做的是把工作区绑到真正的仓库，
// 而不是让 teamwork 在项目目录之上再叠一层空仓库。
var ErrRepositoryRootMismatch = errors.New("worktree: project root is not the repository root")

// baselineStageFileBudget 是基线一次纳管的文件数上界。超界按「项目没有 .gitignore」
// 处理而不是「项目很大」：交回诊断、不把整棵树写进基线。测试可下调。
var baselineStageFileBudget = 20000

// baselineGateArgs 让门禁路径上的 git 命令不触发自动维护（见文件头判据 3）。
var baselineGateArgs = []string{"-c", "gc.auto=0", "-c", "maintenance.auto=false"}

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
	":(exclude).pytest_cache",
	":(exclude).mypy_cache",
	":(exclude).ruff_cache",
	":(exclude).tox",
	":(exclude)target",
	":(exclude)dist",
}

// EnsureRepository 保证 root 是带 HEAD 的 Git 工作区。
//
// 返回值语义：
//   - 已是 Git 仓库且基线有内容：零写入；
//   - 不是 Git 仓库：`git init` + 一次基线提交（暂存有上界，见 baselineStageFileBudget）；
//   - 根下面已有别的仓库：不初始化，交回点名该仓库的错误；
//   - 暂存没做成（超时/失败/超上界）：先把索引清空再提交**空**基线（HEAD 可派生、
//     不阻塞派工），然后交回包装了 ErrBaselineIncomplete 的诊断；
//   - 基线是空树（上一次没纳管）：重试一次纳管，成功即自我修复，失败继续交回诊断；
//   - 任一步失败：交回带 root 与步骤的原始错误。
func EnsureRepository(root string) error {
	root, err := prepareProjectRoot(root)
	if err != nil {
		return err
	}
	if _, err := baselineGit(root, "rev-parse", "--is-inside-work-tree"); err != nil {
		if nested := firstNestedRepository(root); nested != "" {
			return fmt.Errorf("%w: %s is not a git repository, but it contains one at %s; bind the workspace to %s (or run git init in %s yourself) — initializing a repository here would commit the whole tree",
				ErrRepositoryRootMismatch, root, nested, nested, root)
		}
		if _, initErr := baselineGit(root, "init"); initErr != nil {
			return fmt.Errorf("worktree: git init %s: %w", root, initErr)
		}
	}
	headExists := false
	if _, err := baselineGit(root, "rev-parse", "--verify", "HEAD"); err == nil {
		headExists = true
	}
	if headExists {
		empty, treeErr := baselineTreeEmpty(root)
		if treeErr != nil || !empty {
			return nil
		}
		// 基线是空树：要么上一次没能纳管（下面重试自我修复），要么项目本来没有可见文件。
	}
	staged, err := stageBaseline(root)
	if err != nil {
		readIndexEmpty(root)
		if cerr := commitBaseline(root); cerr != nil {
			return fmt.Errorf("worktree: %s: %v: %w", root, err, cerr)
		}
		return baselineIncompleteError(root, err)
	}
	if staged == 0 && headExists {
		// 项目没有可纳管的可见文件：HEAD 已可派生，不再造无意义的提交。
		readIndexEmpty(root)
		return nil
	}
	return commitBaseline(root)
}

// prepareProjectRoot 校验并归一化绑定项目根（原有入口校验，语义不变）。
func prepareProjectRoot(root string) (string, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return "", fmt.Errorf("worktree: project root is empty")
	}
	info, err := os.Stat(root)
	if err != nil {
		return "", fmt.Errorf("worktree: inspect project root %s: %w", root, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("worktree: project root is not a directory: %s", root)
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("worktree: resolve project root: %w", err)
	}
	return abs, nil
}

// baselineGit 是门禁路径上唯一的 git 入口：固定带 gc.auto=0 / maintenance.auto=false。
func baselineGit(root string, args ...string) (string, error) {
	full := append(append([]string{}, baselineGateArgs...), args...)
	return GitRunner(root, full...)
}

// firstNestedRepository 报告 root 下一层里已经存在的 Git 仓库路径。
//
// 判据只看「子目录里有 .git」（目录或 gitfile 都算），不递归、不猜工作区结构：
// 唯一目的是在 `git init` 之前拦住「把别的项目目录当工作区根」这一类误绑定。
func firstNestedRepository(root string) string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == ".git" {
			continue
		}
		candidate := filepath.Join(root, entry.Name())
		if _, err := os.Stat(filepath.Join(candidate, ".git")); err == nil {
			return candidate
		}
	}
	return ""
}

// stageBaseline 把项目可见文件暂存进索引，返回暂存条目数。
//
// 上界有两道：`git add` 的 10s 超时（goal_plan 不能无限等）与文件数预算
// （挡「没有 .gitignore 的大目录」）。任一触发都返回错误，由调用方清空索引。
func stageBaseline(root string) (int, error) {
	args := append(append([]string{}, baselineGateArgs...), "add", "--", ".")
	args = append(args, baselineStageExcludes...)
	if _, err := gitRunnerWithTimeout(root, baselineStageTimeout, args...); err != nil {
		return 0, fmt.Errorf("git add -- . (timeout %s): %w", baselineStageTimeout, err)
	}
	out, err := baselineGit(root, "diff", "--cached", "--name-only", "--", ".")
	if err != nil {
		return 0, fmt.Errorf("count staged files: %w", err)
	}
	staged := countNonEmptyLines(out)
	if staged > baselineStageFileBudget {
		return staged, fmt.Errorf("%d files exceed the staging budget of %d", staged, baselineStageFileBudget)
	}
	return staged, nil
}

// readIndexEmpty 把索引清成空树。**不依赖 HEAD**：首次初始化时 HEAD 还不存在。
func readIndexEmpty(root string) {
	_, _ = baselineGit(root, "read-tree", "--empty")
}

// commitBaseline 建立基线提交。索引为空时用 --allow-empty 造出真空树提交；
// 索引里有暂存内容时就是普通提交（这是「纳管成功」的正常路径）。
func commitBaseline(root string) error {
	if _, err := baselineGit(root,
		"-c", "user.name=Seelex",
		"-c", "user.email=seelex@local",
		"commit", "--allow-empty", "--quiet", "-m", baselineCommitMessage,
	); err != nil {
		return fmt.Errorf("worktree: create baseline commit %s: %w", root, err)
	}
	return nil
}

// baselineTreeEmpty 报告 HEAD 的树是否为空（空 = 基线里没有任何文件）。
func baselineTreeEmpty(root string) (bool, error) {
	out, err := baselineGit(root, "ls-tree", "--name-only", "HEAD")
	if err != nil {
		return false, err
	}
	return countNonEmptyLines(out) == 0, nil
}

// baselineIncompleteError 把「基线没纳管项目文件」收敛成一条可处置的诊断：
// 说清已建立空基线（不会阻塞派工）、后果（现场是空目录）和下一步（补 .gitignore 后重试）。
func baselineIncompleteError(root string, cause error) error {
	return fmt.Errorf("%w: %s — an empty baseline was created so worktrees stay derivable and goal_plan keeps going, but the project files were NOT included, so derived worktrees would start empty; add a .gitignore for virtualenvs/backups/build output (or run `git add -A && git commit` yourself) and retry: %v",
		ErrBaselineIncomplete, root, cause)
}

// countNonEmptyLines 数非空行（git 列表输出的条目数）。
func countNonEmptyLines(out string) int {
	count := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) != "" {
			count++
		}
	}
	return count
}
