// 工作树侧的可逆点：用 git 自己的对象库当仓库，**不复制文件、不碰 HEAD**。
//
// 关键手法（每一步都有它必须这样的理由）：
//   - 用 `GIT_INDEX_FILE` 指向一个临时索引，再 `git add -A`：这样能拿到"工作树
//     现在的完整内容"（含未跟踪文件），而**不动仓库的真实索引**——真实索引里可能
//     正躺着用户 `git add` 了一半的改动。
//   - `git write-tree` + `git commit-tree`：写出一个内容快照提交，父提交是当时的
//     HEAD；再 `git update-ref` 到 `refs/seelex/checkpoints/<id>`。全程工作区与
//     HEAD 都不变，所以"立恢复点"这个动作本身是零副作用的。
//   - 回退 = `reset --hard <base>`（把 HEAD 与索引带回批准前）→ `checkout <ref> -- .`
//     （把批准前的工作树内容放回来，含未跟踪文件）→ **逐个删掉"批准之后新增"的
//     未跟踪路径** → `reset`（把索引退回 base，工作树保持批准前内容）。
//     顺序不能换：删文件必须在 `reset` 之前，否则恢复点里的未跟踪文件会被当成
//     "批准后新增"删掉。
//   - **绝不 `git clean -fdq` 整树清空**：`clean` 删的是"所有未跟踪文件"，其中
//     包括**批准之前就已经在那里**的草稿（用户 `git add` 到一半、`_probe/` 之类）。
//     那些文件不在任何 tree/ref 里，删了不等于"回到批准前"，而是**不可恢复的
//     净损失**。所以 `Capture` 用 `git ls-files --others --exclude-standard` 把
//     当时的未跟踪清单钉进恢复点，`Restore` 只删"现在有、立点时没有"的那部分。
package checkpoint

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Git 是 Workspace 的 git 实现（每次操作都起一个 git 进程，不做长驻句柄）。
type Git struct {
	// Binary 是 git 可执行文件，空 = "git"（走 PATH）。
	Binary string
}

// Head 读当前 HEAD 提交。
func (git *Git) Head(root string) (string, error) {
	out, err := git.run(root, nil, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// Status 读工作树状态（`git status --porcelain`，一行一条）。
func (git *Git) Status(root string) ([]string, error) {
	out, err := git.run(root, nil, "status", "--porcelain")
	if err != nil {
		return nil, err
	}
	return splitLines(out), nil
}

// Root 回答"这个目录属于哪个工作树根"（回退前用它核对场地）。
func (git *Git) Root(root string) (string, error) {
	out, err := git.run(root, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// GitDir 回答仓库的 git 目录（恢复点记录落在 `<git-dir>/seelex/checkpoints/`）。
func (git *Git) GitDir(root string) (string, error) {
	out, err := git.run(root, nil, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// Capture 立一个恢复点：返回 ref / 快照提交 / 基点 HEAD / 当时状态。
func (git *Git) Capture(root, id string) (WorktreePoint, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return WorktreePoint{}, errors.New("checkpoint: worktree root is required")
	}
	if strings.TrimSpace(id) == "" {
		return WorktreePoint{}, errors.New("checkpoint: point id is required")
	}
	base, err := git.Head(root)
	if err != nil {
		return WorktreePoint{}, err
	}
	status, err := git.Status(root)
	if err != nil {
		return WorktreePoint{}, err
	}
	// 先把"此刻已有的未跟踪文件"钉住：回退时这是唯一能把"人本来就放着的草稿"
	// 和"执行期新建的产物"区分开的依据（两者都不在 tree/ref 里，只能靠清单）。
	untracked, err := git.Untracked(root)
	if err != nil {
		return WorktreePoint{}, err
	}
	tempDir, err := os.MkdirTemp("", "seelex-checkpoint-index-")
	if err != nil {
		return WorktreePoint{}, err
	}
	defer os.RemoveAll(tempDir)
	indexFile := filepath.Join(tempDir, "index")
	env := []string{"GIT_INDEX_FILE=" + indexFile}
	if _, err := git.run(root, env, "add", "-A", "--", "."); err != nil {
		return WorktreePoint{}, fmt.Errorf("checkpoint: snapshot worktree: %w", err)
	}
	tree, err := git.run(root, env, "write-tree")
	if err != nil {
		return WorktreePoint{}, fmt.Errorf("checkpoint: write tree: %w", err)
	}
	commit, err := git.run(root, nil, "commit-tree", strings.TrimSpace(tree), "-p", base,
		"-m", "seelex checkpoint "+id)
	if err != nil {
		return WorktreePoint{}, fmt.Errorf("checkpoint: commit tree: %w", err)
	}
	ref := RefPrefix + id
	if _, err := git.run(root, nil, "update-ref", ref, strings.TrimSpace(commit)); err != nil {
		return WorktreePoint{}, fmt.Errorf("checkpoint: update ref: %w", err)
	}
	return WorktreePoint{
		Root:           root,
		Ref:            ref,
		Commit:         strings.TrimSpace(commit),
		Base:           base,
		Status:         status,
		Untracked:      untracked,
		UntrackedKnown: true,
	}, nil
}

// Untracked 列出当前工作树里的未跟踪文件（相对工作树根，已排除 `.gitignore`
// 覆盖的忽略文件——与 `git clean -fd` 同一口径：`-x` 才删忽略文件）。
//
// 用 `-z` 而不是默认输出：默认输出会把含空格/中文的路径加上引号与转义，
// 那份字符串没法直接当路径用。
func (git *Git) Untracked(root string) ([]string, error) {
	out, err := git.run(root, nil, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, fmt.Errorf("checkpoint: list untracked files: %w", err)
	}
	paths := []string{}
	for _, field := range strings.Split(out, "\x00") {
		if field == "" {
			continue
		}
		paths = append(paths, filepath.ToSlash(field))
	}
	return paths, nil
}

// Restore 把工作树退回恢复点。返回读数交给调用方核对（不在这里判断"干净"，
// 因为批准前本来就可能是脏的；判据是"与批准前一致"，由 Service 比较）。
//
// 未跟踪文件的处置是这里唯一的"删"动作，口径必须精确：**只删立点之后新出现的
// 未跟踪路径**。整树 `git clean -fdq` 会把批准前就存在的草稿一起删掉，而那些
// 文件不在任何 tree/ref 里，删掉不可恢复 —— 所以恢复点没有这份清单时宁可直接
// 拒绝回退（ErrUntrackedUnknown），也不许按"当时大概没有未跟踪文件"去猜。
func (git *Git) Restore(point WorktreePoint) (RestoreReport, error) {
	root := point.Root
	if err := sameRootOrErr(git, root); err != nil {
		return RestoreReport{}, err
	}
	if !point.UntrackedKnown {
		return RestoreReport{}, fmt.Errorf("%w：%s（重立一个恢复点再回退）", ErrUntrackedUnknown, point.Ref)
	}
	report := RestoreReport{
		StatusBefore:       point.Status,
		PreservedUntracked: point.Untracked,
	}
	before, err := git.Head(root)
	if err != nil {
		return RestoreReport{}, err
	}
	report.HeadBefore = before
	if strings.TrimSpace(point.Base) != "" {
		if count, err := git.run(root, nil, "rev-list", "--count", point.Base+".."+before); err == nil {
			report.DiscardedCommits, _ = strconv.Atoi(strings.TrimSpace(count))
		}
	}
	// 差集必须在 reset/checkout **之前**取：checkout 会把批准前的未跟踪文件放回
	// 工作树，之后再列就分不清"立点时就有的"和"执行期新建的"了。
	current, err := git.Untracked(root)
	if err != nil {
		return report, err
	}
	added := withoutPreserved(current, point.Untracked)
	if _, err := git.run(root, nil, "reset", "--hard", point.Base); err != nil {
		return report, fmt.Errorf("checkpoint: reset to base: %w", err)
	}
	if _, err := git.run(root, nil, "checkout", point.Ref, "--", "."); err != nil {
		return report, fmt.Errorf("checkpoint: restore worktree content: %w", err)
	}
	removed, err := removeAddedPaths(root, added)
	report.RemovedUntracked = removed
	if err != nil {
		return report, fmt.Errorf("checkpoint: drop post-checkpoint files: %w", err)
	}
	if _, err := git.run(root, nil, "reset", "-q"); err != nil {
		return report, fmt.Errorf("checkpoint: restore index: %w", err)
	}
	after, err := git.Head(root)
	if err != nil {
		return report, err
	}
	report.HeadAfter = after
	status, err := git.Status(root)
	if err != nil {
		return report, err
	}
	report.StatusAfter = status
	return report, nil
}

// withoutPreserved 返回 "在 current 里但不在 preserved 里" 的路径（保留原有顺序）。
func withoutPreserved(current, preserved []string) []string {
	keep := make(map[string]struct{}, len(preserved))
	for _, path := range preserved {
		keep[filepath.ToSlash(path)] = struct{}{}
	}
	added := make([]string, 0, len(current))
	for _, path := range current {
		normalized := filepath.ToSlash(path)
		if _, ok := keep[normalized]; ok {
			continue
		}
		added = append(added, normalized)
	}
	return added
}

// removeAddedPaths 逐个删除"立点之后新增"的未跟踪路径，返回真正删掉的清单。
//
// 三个必须守住的口径：
//   - 只走相对路径且必须落在工作树根之内（`..`/绝对路径一律拒绝）——回退动作不该
//     有能力碰到工作树之外的文件；
//   - 已经不存在的路径不算错（执行期建了又自己删掉是常态）；
//   - 删空了的目录顺手收掉（`git clean -fd` 原来连目录一起删）；`os.Remove` 只在
//     目录空时成功，所以还装着批准前文件的目录不会被碰。
func removeAddedPaths(root string, paths []string) ([]string, error) {
	rootClean := filepath.Clean(root)
	removed := make([]string, 0, len(paths))
	for _, path := range paths {
		absolute := filepath.Clean(filepath.Join(rootClean, filepath.FromSlash(path)))
		relative, err := filepath.Rel(rootClean, absolute)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(path) {
			return removed, fmt.Errorf("checkpoint: %q 不在工作树 %s 之内，拒绝删除", path, rootClean)
		}
		if err := os.Remove(absolute); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return removed, err
		}
		removed = append(removed, filepath.ToSlash(relative))
		pruneEmptyParents(rootClean, filepath.Dir(absolute))
	}
	return removed, nil
}

// pruneEmptyParents 从 dir 起向上收掉空目录，止于工作树根。
func pruneEmptyParents(root, dir string) {
	for {
		clean := filepath.Clean(dir)
		if clean == root || !strings.HasPrefix(clean, root+string(filepath.Separator)) {
			return
		}
		if err := os.Remove(clean); err != nil {
			return
		}
		dir = filepath.Dir(clean)
	}
}

// sameRootOrErr 核对"要回退的目录确实属于恢复点记录的那个工作树"。
func sameRootOrErr(git *Git, root string) error {
	top, err := git.Root(root)
	if err != nil {
		return err
	}
	if !sameRoot(top, root) {
		return fmt.Errorf("%w: %s 不是 %s 的工作树根", ErrWorktreeMoved, root, top)
	}
	return nil
}

// run 执行一条 git 命令（环境变量在继承当前环境的基础上叠加 env）。
func (git *Git) run(root string, env []string, args ...string) (string, error) {
	binary := strings.TrimSpace(git.Binary)
	if binary == "" {
		binary = "git"
	}
	command := exec.Command(binary, append([]string{"-C", root}, args...)...)
	if len(env) > 0 {
		command.Env = append(os.Environ(), env...)
	}
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		return "", fmt.Errorf("checkpoint: git %s: %s", strings.Join(args, " "), message)
	}
	return stdout.String(), nil
}

func splitLines(out string) []string {
	lines := []string{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		lines = append(lines, line)
	}
	return lines
}
