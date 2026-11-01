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
//     （把批准前的工作树内容放回来，含未跟踪文件）→ `clean -fd`（删掉批准之后
//     新冒出来的文件）→ `reset`（把索引退回 base，工作树保持批准前内容）。
//     顺序不能换：`clean` 必须在 `reset` 之前，否则恢复点里的未跟踪文件会被当成
//     "批准后新增"删掉。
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
		Root:   root,
		Ref:    ref,
		Commit: strings.TrimSpace(commit),
		Base:   base,
		Status: status,
	}, nil
}

// Restore 把工作树退回恢复点。返回读数交给调用方核对（不在这里判断"干净"，
// 因为批准前本来就可能是脏的；判据是"与批准前一致"，由 Service 比较）。
func (git *Git) Restore(point WorktreePoint) (RestoreReport, error) {
	root := point.Root
	if err := sameRootOrErr(git, root); err != nil {
		return RestoreReport{}, err
	}
	report := RestoreReport{StatusBefore: point.Status}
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
	if _, err := git.run(root, nil, "reset", "--hard", point.Base); err != nil {
		return RestoreReport{}, fmt.Errorf("checkpoint: reset to base: %w", err)
	}
	if _, err := git.run(root, nil, "checkout", point.Ref, "--", "."); err != nil {
		return RestoreReport{}, fmt.Errorf("checkpoint: restore worktree content: %w", err)
	}
	if _, err := git.run(root, nil, "clean", "-fdq"); err != nil {
		return RestoreReport{}, fmt.Errorf("checkpoint: drop post-checkpoint files: %w", err)
	}
	if _, err := git.run(root, nil, "reset", "-q"); err != nil {
		return RestoreReport{}, fmt.Errorf("checkpoint: restore index: %w", err)
	}
	after, err := git.Head(root)
	if err != nil {
		return RestoreReport{}, err
	}
	report.HeadAfter = after
	status, err := git.Status(root)
	if err != nil {
		return RestoreReport{}, err
	}
	report.StatusAfter = status
	return report, nil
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
