// worktree 的 git 读写面：列举/解析 worktree、脏检查、分支与提交计数、清理与冲突探测。
//
// 为什么单独成文件：`worktree_manager.go` 已到行数预算（contract/architecture_test.go
// 的 oversizedFileBudget，「要长大先拆」）。这一片都是「对 git 说一句话、解析它回的话」，
// 与 WorkItem 生命周期（Begin/Finish/Release/Prune 状态机）无交叉，整块搬出只改位置。

package worktree

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/backend/limit/gate"
	"github.com/RedHuang-0622/seelex/internal/winhide"
)

type worktreeEntry struct{ path, branch string }

// listWorktrees 列出本仓库的全部 worktree（main + 各现场）。
func (w *WorktreeManager) listWorktrees(root string) ([]worktreeEntry, error) {
	out, err := w.git(root, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	return parseWorktreeList(out), nil
}

// parseWorktreeList 解析 `git worktree list --porcelain` 的读数——**worktree 清单
// 只有这一份解析**（在册判定与列表都转调它，不再各自去啃人读格式）。
func parseWorktreeList(out string) []worktreeEntry {
	var entries []worktreeEntry
	current := worktreeEntry{}
	flush := func() {
		if current.path != "" {
			entries = append(entries, current)
		}
		current = worktreeEntry{}
	}
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, "worktree "):
			current.path = strings.TrimPrefix(line, "worktree ")
		case strings.HasPrefix(line, "branch "):
			current.branch = strings.TrimPrefix(strings.TrimPrefix(line, "branch "), "refs/heads/")
		}
	}
	flush()
	return entries
}

// isManagedPath 判定一个 worktree 路径是否由本管理器命名（`<repoBase>-seelex-<nodeID>`，
// 与 Begin 同一条命名规则）。
func (w *WorktreeManager) isManagedPath(root, path string) bool {
	return strings.HasPrefix(filepath.Base(path), sceneDirPrefix(filepath.Base(root)))
}

// pathDirty 报告某个 worktree 是否有未提交改动。判据只有一份，见 pathDirtyWith。
func (w *WorktreeManager) pathDirty(path string) (bool, error) {
	return pathDirtyWith(w.git, path)
}

// PathDirty 报告某个工作区是否有未提交改动（包级入口：编排面用它）。
// 与组件内部（w.pathDirty / w.worktreeDirty）**同一份判据**，只是 git 注入点不同
// （GitRunner / w.git）。
func PathDirty(path string) (bool, error) {
	return pathDirtyWith(GitRunner, path)
}

// pathDirtyWith 是**脏判定的唯一实现**：`git status --porcelain` 非空即脏。
//
// ⚠ CRLF 幻影脏的**唯一修复点就是下面这一行**（`status --porcelain`）：本仓库
// `core.autocrlf=true`，行尾差异会让"内容其实一样"的文件被判成已修改。事故形状
// （见 docs/devlog/2026-08-11-agent-self-review.md）：收尾段这条判据在 worktree 里报 62 个"已修改"文件，
// 而 `git diff --ignore-cr-at-eol` 比完是空的、文件内容哈希 主工作区 == worktree。
// 要收窄这个判据（例如换成 `git diff --ignore-cr-at-eol --quiet`，或显式关掉
// autocrlf 再比）只在这里改一处——**但那是一次语义变更，得先有红灯用例**，
// 不许顺手改（本轮的 e2e/workunit_ports_test.go 那条"既有一律不动"的口径同样适用）。
func pathDirtyWith(git gitFn, path string) (bool, error) {
	out, err := git(path, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

func (w *WorktreeManager) isGitRepository(root string) bool {
	if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
		return true
	}
	_, err := w.git(root, "rev-parse", "--is-inside-work-tree")
	return err == nil
}

func (w *WorktreeManager) branchBehindBase(nodeID string, wt *NodeWorktree) (bool, error) {
	kind, target := classifySceneMergeTarget(wt.MainBranch)
	if kind != sceneMergeTargetBranch {
		if kind == sceneMergeTargetMissing {
			// 空栏**绝不拼** `HEAD..`：git 对空的一侧不报错、静默给 0（本机 git 2.51 实测
			// `git rev-list --count "HEAD.."` → `0`，exit 0），于是"缺栏"会被读成"没有落后"，
			// 一路静默走到 `cleanup` ——现场与分支一起被删、产出一个字节都没合回来，Finish 还报成功。
			return false, missingMergeTarget(nodeID, wt)
		}
		// 游离 HEAD：没有可比较的目标分支，不拼空 ref（合进当前 HEAD 的语义由 alignMergeTarget 维持）。
		return false, nil
	}
	out, err := w.git(wt.Path, "rev-list", "--count", "HEAD.."+target)
	if err != nil {
		return false, err
	}
	count, convErr := strconv.Atoi(strings.TrimSpace(out))
	if convErr != nil {
		return false, convErr
	}
	return count > 0, nil
}

func (w *WorktreeManager) commitCountSince(nodeID string, wt *NodeWorktree) (int, error) {
	if strings.TrimSpace(wt.BaseCommit) == "" {
		// 同 branchBehindBase：空栏**绝不拼** `..HEAD`（git 静默给 0）——否则"有产出要合回"会被
		// 读成"没有提交"，`finishOnce` 随即把现场当空现场 `cleanup` 掉。
		return 0, missingBaseline(nodeID, wt)
	}
	out, err := w.git(wt.Path, "rev-list", "--count", wt.BaseCommit+"..HEAD")
	if err != nil {
		return 0, err
	}
	count, convErr := strconv.Atoi(strings.TrimSpace(out))
	if convErr != nil {
		return 0, convErr
	}
	return count, nil
}

// worktreeDirty 报告某个现场是否有未提交改动：转调唯一实现（键 = wt.Path）。
func (w *WorktreeManager) worktreeDirty(wt *NodeWorktree) (bool, error) {
	return w.pathDirty(wt.Path)
}

func (w *WorktreeManager) conflictFilesIn(dir string) ([]string, error) {
	out, err := w.git(dir, "diff", "--name-only", "--diff-filter=U")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			files = append(files, line)
		}
	}
	return files, nil
}

// cleanup 是收尾自动释放的入口（Finish 的两条成功路径）。释放判据只有一份，见
// cleanupWorktreeWith：这里只把本组件的 git 注入点传下去。
func (w *WorktreeManager) cleanup(root string, wt *NodeWorktree) error {
	return cleanupWorktreeWith(w.git, root, wt)
}

// GitRunner 执行 git 命令（worktree 测试可用真实 git；命令经 ConfigureHiddenCommand
// 隐藏窗口，Windows 兼容）。60s 超时防挂起。
func GitRunner(root string, args ...string) (string, error) {
	return gitRunnerWithTimeout(root, 60*time.Second, args...)
}

func gitRunnerWithTimeout(root string, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	winhide.Apply(cmd)
	cmd.Dir = root
	security.ConfigureHiddenCommand(cmd)
	var out, errOut strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("git %v: timed out after %s", args, timeout)
	}
	if err != nil {
		return strings.TrimSpace(errOut.String()), fmt.Errorf("git %v: %w", args, err)
	}
	return strings.TrimSpace(out.String()), nil
}

// CleanupWorktree 删除 worktree 及其分支（合并完成后或无可合并提交时）。
// 包级薄包装：测试与宿主验收释放直接调用；组件内部走
// w.cleanup——两条入口转调**同一份实现**（cleanupWorktreeWith），只是 git 注入点不同
// （GitRunner / w.git），因此不可能再出现"同一个现场、两条入口两个结论"。
func CleanupWorktree(root string, wt *NodeWorktree) error {
	return cleanupWorktreeWith(GitRunner, root, wt)
}

// cleanupWorktreeWith 是**现场释放的唯一实现**：判据 = 「git 登记不在（或 remove 成功）
// = 已释放；登记还在而 `worktree remove --force` 失败 = 真失败，把 git 原文交回调用方」。
//
// **释放幂等**（2026-10-03 缺陷 A）：现场可能已被**上游**先收走——worker 回合结束的
// 自动尾插（MergeWorkspace → WorktreeManager.Finish → cleanup）在"有提交已合并 / 无
// 提交且干净"两条成功路径上都会 `git worktree remove`，但**没有**配一次 Release，于是
// 注册表与账本里的绑定还在、磁盘上的目录已经没了。随即 `team_accept` 的释放步骤对
// 同一份绑定**再动手一次**，就会对着一个已不存在的路径跑 `git worktree remove --force`，
// git 报 `exit status 128 / '<path>' is not a working tree`，把工作项卡在 review、
// 下游里程碑闸门打不开。
//
// 判据重复的代价（2026-10-06 收口）：幂等口径当时只落在包级那一份，收尾自动释放那一份
// 照旧非幂等，于是**同一个现场、两条入口两个结论**——见 worktree_release_judgment_test.go。
// 现在两条入口共用本函数。
//
// 真正的问题**不掩盖**：目录还在、且仍在 `git worktree list` 里，而 `git worktree
// remove --force` 失败时，照旧把 git 的原文（runner 的第一个返回值就是这条命令的
// stderr）带在报错里返回（调用方显式报错）。
func cleanupWorktreeWith(git gitFn, root string, wt *NodeWorktree) error {
	if wt == nil {
		return nil
	}
	// 顺序有意如此：**先动手、再按 git 登记判定**（不看 os.Stat）。
	// 权威不是"目录在不在"，而是"git 还认不认这份登记"：目录不在了而登记还在时，
	// `git worktree remove --force` 自己就把登记清掉（exit 0）；反过来，登记被
	// 上游收走了，这条命令会以 128 失败——那才是"已释放过"。把"目录不在了"当成
	// "已经放干净了"会漏掉真正的失败，也会让"收尾自动释放"与"验收释放"两条入口
	// 又分岔（2026-10-06 之前就是这样分岔的）。
	stderr, err := git(root, "worktree", "remove", "--force", wt.Path)
	if err == nil {
		deleteWorktreeBranchWith(git, root, wt.Branch)
		return nil
	}
	if !worktreeRegisteredWith(git, root, wt.Path) {
		// git 已不认识这个 worktree（登记被上游/手工收走，或本就没登记过）：
		// 这是"已释放过"，不是 remove 失败；只清可能残留的分支名。
		deleteWorktreeBranchWith(git, root, wt.Branch)
		return nil
	}
	return worktreeRemoveError(wt.Path, stderr, err)
}

// worktreeRemoveError 把 git 的原文留在报错里：注入的 runner 的第一个返回值就是这条
// 命令的 stderr（例如 `fatal: cannot remove a locked working tree; use 'remove -f -f'
// to override or unlock first`），只回 `exit status 128` 等于把"为什么没删掉"丢掉。
func worktreeRemoveError(path, stderr string, err error) error {
	if detail := strings.TrimSpace(stderr); detail != "" {
		return fmt.Errorf("git worktree remove --force %s: %s: %w", path, detail, err)
	}
	return fmt.Errorf("git worktree remove --force %s: %w", path, err)
}

// deleteWorktreeBranchWith 删除本地分支，忽略"分支不存在"（释放幂等的另一半：分支可能
// 已被上游一并删掉）。
func deleteWorktreeBranchWith(git gitFn, root, branch string) {
	if strings.TrimSpace(branch) == "" {
		return
	}
	_, _ = git(root, "branch", "-D", branch)
}

// gitWorktreeRegistered 报告某个路径是否仍在 `git worktree list` 的清单里
// （登记还在 = 还没释放；已不在 = 已释放，释放据此幂等）。包级薄包装：接线真实 git；
// 解析与比较只有一份（parseWorktreeList + worktreePathEqual）。
func gitWorktreeRegistered(root, path string) bool {
	return worktreeRegisteredWith(GitRunner, root, path)
}

// worktreeRegisteredWith 用注入的 git 判定"这条路径还在不在册"：清单按 porcelain 解析
// （唯一解析），路径比较统一走 worktreePathEqual。
func worktreeRegisteredWith(git gitFn, root, path string) bool {
	out, err := git(root, "worktree", "list", "--porcelain")
	if err != nil {
		return false
	}
	for _, entry := range parseWorktreeList(out) {
		if worktreePathEqual(entry.path, path) {
			return true
		}
	}
	return false
}

// worktreePathEqual 比较两个路径是否是同一个 worktree。
//
// 判据分两层：
//
//  1. **文件身份**（`os.SameFile`）：磁盘上指向同一个对象就算相等。这一层兜住字符串
//     抹不平的差异——最典型的是 Windows 的 8.3 短名：GitHub 的 Windows runner 把 TEMP
//     设成 `C:\Users\RUNNER~1\AppData\Local\Temp`，而 `git worktree list --porcelain`
//     打的是 `GetFinalPathNameByHandle` 解析后的长名（`C:\Users\runneradmin\…`）。两串
//     归一化后仍然不等，现场于是"没人认识"：认领失败 → 被当孤儿回收（真真机故障：
//     未提交产出连带现场一起被删）。文件身份不看这两串长什么样。
//  2. **字符串归一化**（分隔符 / 盘符大小写 / 尾部斜杠）：路径已经不在磁盘上时
//     （回收判定、`prune` 之后、手工移走的目录）身份层无从下手，退回这一层。
func worktreePathEqual(a, b string) bool {
	if sameFileIdentity(a, b) {
		return true
	}
	return strings.EqualFold(canonicalWorktreePath(a), canonicalWorktreePath(b))
}

// canonicalWorktreePath 归一化路径并尽可能解析已存在前缀的符号链接与
// Windows 8.3 短路径（如 RUNNER~1 → runneradmin）。即使叶子目录已被 Prune 删除，
// 仍可通过父目录解析出一致的长路径。
func canonicalWorktreePath(p string) string {
	cleaned := filepath.Clean(p)
	if cleaned == "" || cleaned == "." {
		return cleaned
	}
	cur := cleaned
	var tail []string
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return strings.TrimRight(filepath.ToSlash(filepath.Clean(resolved)), "/")
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
	return strings.TrimRight(filepath.ToSlash(cleaned), "/")
}

// sameFileIdentity 报告两个路径是否指向同一个文件系统对象（任一不存在 → false，
// 交给调用方退回字符串比较）。
func sameFileIdentity(a, b string) bool {
	aInfo, aErr := os.Stat(a)
	if aErr != nil {
		return false
	}
	bInfo, bErr := os.Stat(b)
	if bErr != nil {
		return false
	}
	return os.SameFile(aInfo, bInfo)
}

// ConflictFilesIn 列出目录（worktree 或主工作区）中的冲突文件
// （rebase/merge 失败后诊断用；rebase 冲突在 worktree，merge 冲突在主工作区）。
// 包级薄包装：worktree_test.go 直接调用；组件内部走 w.conflictFilesIn。
func ConflictFilesIn(dir string) ([]string, error) {
	out, err := GitRunner(dir, "diff", "--name-only", "--diff-filter=U")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			files = append(files, line)
		}
	}
	return files, nil
}
