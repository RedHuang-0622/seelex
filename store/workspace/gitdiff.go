package workspace

// 工作区未提交改动的**只读 unified diff** 通道（gitdiff.go，HITL 证据面 H1）。
//
// 与 gitchanges.go 的分工是硬边界，不是风格选择：
//   - GitChanges 是元数据面（路径/状态/统计），一次列改动会被反复调用，所以它
//     一个字节的补丁都不带；
//   - GitDiff 是按需拉取的证据面：人针对某几条路径要看 diff 时才走它。diff 正文
//     永远不进元数据面，否则"列一次改动"就变成"拖一遍全文"。
//
// 三条收敛在这里做掉，不让展示层各自实现：
//  1. 可见性边界——复用 sanitizeWorkspaceRelPath（与 ReadFile/GitCommitFileContent
//     同一条）：相对路径 + containment、忽略目录、敏感文件名。被拦下的目标计入
//     Result.Filtered 并显式告知"另有 N 条未展示"，不静默省略。
//  2. 基准说清——Origin 标明这条 diff 在跟什么比（HEAD / 无提交时的索引 / 未跟踪
//     文件对空文件）。"看 diff 却不知道在跟谁比"等于没看。
//  3. 截断显式——每条 diff 都有字节上限与行数上限，达到即置 Truncated（并在正文
//     末尾留一条说明行），绝不悄悄截半截。
//
// 命令形状固定 argv、不经过 shell、带超时、读端有界（大补丁不会整份进内存）：
//   - `--no-pager` + `core.quotepath=false`：不经分页器，中文路径不转八进制；
//   - `--no-color`：终端着色字符混进正文会让"我看到的"与"git 说的"分叉；
//   - `--` 之后才是路径（路径永远不被当选项解析）；范围天然钉在工作区子树内，
//     因为 pathspec 相对 `-C rootAbs`（工作区根）解释。

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/winhide"
)

const (
	// gitDiffTimeout 是每条 git 命令的单次超时（diff 比 status 重，但仍是只读查询）。
	gitDiffTimeout = 10 * time.Second
	// gitDiffNullDevice 是 `git diff --no-index` 的空文件侧：未跟踪文件没有旧版本，
	// 基准就是空文件（Git for Windows 同样认这个写法）。
	gitDiffNullDevice = "/dev/null"
	// gitDiffContextLines 是 hunk 上下文行数（与 git 默认值一致，显式写出来是为了
	// 让"看到几行上下文"成为契约的一部分，而不是某个 git 版本的默认）。
	gitDiffContextLines = "3"
)

// GitDiff 拉取 root 内若干路径的 unified diff（只读，按需）。
//
// 非 git 仓库 / git 不可用 / 超时：以 Result.Error 返回展示文案（非致命），调用方
// 仍拿到 Result。目标路径形状非法（空串）：返回 Go error（调用方传错参数）。敏感
// 文件名或工作区之外的路径：不展示，计入 Result.Filtered。
func (r *Repo) GitDiff(root string, query dto.WorkspaceDiffQuery) (dto.WorkspaceDiffResult, error) {
	rootAbs, err := resolveGitRoot(root, "git diff")
	if err != nil {
		return dto.WorkspaceDiffResult{}, err
	}
	if len(query.Targets) == 0 {
		return dto.WorkspaceDiffResult{}, errors.New("git diff: at least one target path is required")
	}

	limitBytes := query.LimitBytes
	if limitBytes <= 0 {
		limitBytes = dto.DiffDefaultBytes
	}
	if limitBytes > dto.DiffHardBytes {
		limitBytes = dto.DiffHardBytes
	}
	limitLines := query.LimitLines
	if limitLines <= 0 {
		limitLines = dto.DiffDefaultLines
	}
	if limitLines > dto.DiffHardLines {
		limitLines = dto.DiffHardLines
	}

	result := dto.WorkspaceDiffResult{
		Diffs:      make([]dto.WorkspaceDiffFile, 0, len(query.Targets)),
		LimitBytes: limitBytes,
		LimitLines: limitLines,
		Root:       rootAbs,
	}
	targets := query.Targets
	if len(targets) > dto.DiffMaxTargets {
		// 目标数超上限：截到上限并显式标记（与条目截断同一口径，不静默丢）。
		targets = targets[:dto.DiffMaxTargets]
		result.Truncated = true
	}

	// 仓库是否已有提交：决定基准是 HEAD 还是"索引 vs 空树"。查一次用整批
	// （同一次调用里的目标共享同一个仓库状态）。
	base := "HEAD"
	hasHead := true
	if _, message := runGitRead([]string{"-C", rootAbs, "rev-parse", "--verify", "--quiet", "HEAD"}, gitDiffTimeout, "git diff 基准查询超时"); message != "" {
		hasHead = false
		base = ""
	}

	for _, target := range targets {
		path, oldPath, ok := diffTargetPaths(target)
		if !ok {
			// 命中可见性边界（敏感文件名 / 忽略目录 / 逃逸根）：不展示，但计数。
			result.Filtered++
			continue
		}
		file, message := gitDiffOne(rootAbs, path, oldPath, hasHead, base, limitBytes, limitLines)
		if message != "" {
			result.Error = message
			return result, nil
		}
		result.Diffs = append(result.Diffs, file)
	}
	return result, nil
}

// diffTargetPaths 归一化一条目标路径（工作区相对，/ 分隔），并过可见性边界。
// ok=false 表示该目标不展示（调用方计入 Filtered）。原路径同样要过边界：重命名
// 的两侧是同一件事的两半，只拦一半会让旧路径从补丁头里漏出去。
func diffTargetPaths(target dto.WorkspaceDiffTarget) (path, oldPath string, ok bool) {
	normalized, err := sanitizeWorkspaceRelPath(target.Path)
	if err != nil {
		return "", "", false
	}
	path = filepath.ToSlash(normalized)
	if strings.TrimSpace(target.OldPath) == "" {
		return path, "", true
	}
	normalizedOld, errOld := sanitizeWorkspaceRelPath(target.OldPath)
	if errOld != nil {
		return "", "", false
	}
	return path, filepath.ToSlash(normalizedOld), true
}

// gitDiffOne 产出一条 diff。返回的 message 非空表示这条查询整体失败（非 git 仓库、
// git 不可用、超时）——调用方把它当结果级文案，不中断整批的其余事实。
func gitDiffOne(rootAbs, path, oldPath string, hasHead bool, base string, limitBytes int64, limitLines int) (dto.WorkspaceDiffFile, string) {
	file := dto.WorkspaceDiffFile{Path: path, OldPath: oldPath, Origin: dto.DiffOriginHead}

	// 状态先问清楚：未跟踪文件与"相对 HEAD 有改动"是两条不同的命令
	// （`git diff HEAD` 对未跟踪文件什么都不输出，静默给空正文等于说谎）。
	statusOut, message := runGitRead([]string{
		"-C", rootAbs,
		"--no-optional-locks",
		"status",
		"--porcelain=v1",
		"-z",
		"-uall",
		"--",
		path,
	}, gitChangesTimeout, "git 改动查询超时")
	if message != "" {
		return file, message
	}
	parsed := parseGitStatusOutput(statusOut, gitChangesScanBudget)
	untracked := false
	for _, change := range parsed.entries {
		if !sameWorkspacePath(change.path, path) {
			continue
		}
		untracked = change.index == '?' && change.worktree == '?'
	}

	var argv []string
	allowExitOne := false
	pathspec := []string{"--", path}
	if oldPath != "" {
		// 重命名：两侧都在 pathspec 里才配得上对（只给新路径会读成"新增"）。
		pathspec = append(pathspec, oldPath)
	}
	switch {
	case untracked:
		file.Origin = dto.DiffOriginUntracked
		allowExitOne = true // --no-index 有差异时退出码 1，那是"有差异"不是失败
		// 未跟踪文件没有旧侧：调用方即便带了 OldPath 也不能拼进 argv——`--no-index`
		// 正好吃两个路径，第三条会被当成 pathspec 限制并以 usage 错误退出（exit 129），
		// 那条错误会把这个文件变成整批失败、卡片直接渲染成错误态。基准既然是空文件，
		// 旧路径在这里本来就没有意义（回显也一并清掉，免得"← 旧路径"说了句没发生的事）。
		file.OldPath = ""
		argv = append([]string{
			"-C", rootAbs, "--no-pager", "-c", "core.quotepath=false",
			"diff", "--no-index", "--no-color", "--unified=" + gitDiffContextLines,
			"--", gitDiffNullDevice,
		}, path)
	case hasHead:
		argv = append([]string{
			"-C", rootAbs, "--no-pager", "-c", "core.quotepath=false",
			"diff", base, "--no-color", "--unified=" + gitDiffContextLines, "-M",
		}, pathspec...)
	default:
		// 仓库还没有提交：基准退回"索引 vs 空树"，并在 Origin 里说明清楚。
		file.Origin = dto.DiffOriginIndex
		argv = append([]string{
			"-C", rootAbs, "--no-pager", "-c", "core.quotepath=false",
			"diff", "--cached", "--no-color", "--unified=" + gitDiffContextLines, "-M",
		}, pathspec...)
	}

	output, overflow, message := runGitDiffOutput(argv, limitBytes, allowExitOne)
	if message != "" {
		return file, message
	}
	text, truncated := clipDiffOutput(output, overflow, limitLines)
	file.Text = text
	file.Bytes = len(text)
	file.Lines = countDiffLines(text)
	file.Truncated = truncated
	file.Binary = diffHasBinaryMarker(text) || !textLikeBytes([]byte(text))
	return file, ""
}

// diffHasBinaryMarker 判断正文是 git 对二进制文件的说明而非文本补丁：git 只给
// 一行 `Binary files a/x and b/x differ`（`--binary` 下才是 `GIT binary patch`）。
// 这一行本身是纯 ASCII，二进制探测（textLikeBytes）看不出它，必须按标记认。
func diffHasBinaryMarker(text string) bool {
	if text == "" {
		return false
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "Binary files ") || strings.HasPrefix(line, "GIT binary patch") {
			return true
		}
	}
	return false
}

// sameWorkspacePath 比较两条路径是否同一处（Windows 上大小写不敏感——git 打印的
// 大小写与调用方传入的写法可能不同）。
func sameWorkspacePath(left, right string) bool {
	return strings.EqualFold(strings.TrimPrefix(left, "./"), strings.TrimPrefix(right, "./"))
}

// clipDiffOutput 把原始输出裁到预算内，并如实回答"是否被截断"。
//
// 两条预算各自生效：字节上限在读端就生效（overflow=true 时已经提前停读），行数
// 上限在这里裁。裁剪点永远落在**行边界**上——半行补丁比没有补丁更容易误导人。
func clipDiffOutput(output []byte, overflow bool, limitLines int) (string, bool) {
	truncated := overflow
	text := string(output)
	if overflow {
		// 读端停在半行上：丢掉最后那半行（不拿半行冒充完整补丁）。
		if cut := strings.LastIndexByte(text, '\n'); cut >= 0 {
			text = text[:cut+1]
		} else {
			text = ""
		}
	}
	if limitLines > 0 {
		if clipped, ok := clipDiffLines(text, limitLines); ok {
			text = clipped
			truncated = true
		}
	}
	return text, truncated
}

// clipDiffLines 把正文裁到前 limitLines 行（保留行尾换行）。ok=true 表示确实裁了。
func clipDiffLines(text string, limitLines int) (string, bool) {
	lines := 0
	for index := 0; index < len(text); index++ {
		if text[index] != '\n' {
			continue
		}
		lines++
		if lines >= limitLines {
			return text[:index+1], true
		}
	}
	return text, false
}

// countDiffLines 数正文里"有内容的行"（末尾换行不算一行）。
func countDiffLines(text string) int {
	trimmed := strings.TrimSuffix(text, "\n")
	if trimmed == "" {
		return 0
	}
	return strings.Count(trimmed, "\n") + 1
}

// runGitDiffOutput 跑一次只读 diff，读端有界：字节预算在内核管道这一层生效
// （大补丁不会整份进内存）。overflow=true 表示撞到字节上限、已提前停读。
// allowExitOne 用于 `--no-index`：有差异时 git 返回 1，那是"有差异"不是失败。
func runGitDiffOutput(argv []string, limitBytes int64, allowExitOne bool) ([]byte, bool, string) {
	ctx, cancel := context.WithTimeout(context.Background(), gitDiffTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", argv...)
	winhide.Apply(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, "git diff: " + err.Error()
	}
	if startErr := cmd.Start(); startErr != nil {
		return nil, false, "git diff: " + startErr.Error()
	}
	chunk, readErr := io.ReadAll(io.LimitReader(stdout, limitBytes+1))
	overflow := int64(len(chunk)) > limitBytes
	if overflow {
		chunk = chunk[:limitBytes]
		// 撞上限就主动停读：git 会在管道破裂时退出非零，那不是失败。
		_ = stdout.Close()
	}
	waitErr := cmd.Wait()
	if readErr != nil {
		return nil, false, "git diff: 读取输出失败: " + readErr.Error()
	}
	if waitErr != nil && !overflow && !(allowExitOne && exitCodeIs(waitErr, 1)) {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = waitErr.Error()
		}
		if ctx.Err() != nil {
			message = "git diff 查询超时"
		}
		return nil, false, message
	}
	return chunk, overflow, ""
}

// exitCodeIs 判断命令是否以指定退出码结束。
func exitCodeIs(err error, code int) bool {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return false
	}
	return exitErr.ExitCode() == code
}
