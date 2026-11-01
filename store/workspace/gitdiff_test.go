package workspace

// gitdiff.go 的判据（H1 证据面）：
//   - 相对 HEAD 的改动、未跟踪文件、重命名、无提交仓库都能给出 unified diff；
//   - 敏感文件名 / 工作区之外的路径被既有可见性边界拦住，并计入 Filtered
//     （面板据此显式说"另有 N 条未展示"）；
//   - 字节/行数超限时标 Truncated，且裁剪点落在行边界上（不出现半行补丁）；
//   - 非 git 目录以 Result.Error 返回（不中断调用）。

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func diffQuery(paths ...string) dto.WorkspaceDiffQuery {
	targets := make([]dto.WorkspaceDiffTarget, 0, len(paths))
	for _, path := range paths {
		targets = append(targets, dto.WorkspaceDiffTarget{Path: path})
	}
	return dto.WorkspaceDiffQuery{Targets: targets}
}

func TestRepoGitDiffModifiedFile(t *testing.T) {
	root := newChangesTestRepo(t)
	writeFile(t, root, "a.txt", "changed")

	result, err := NewRepo().GitDiff(root, diffQuery("a.txt"))
	if err != nil {
		t.Fatalf("GitDiff: %v", err)
	}
	if result.Error != "" {
		t.Fatalf("unexpected error payload: %s", result.Error)
	}
	if len(result.Diffs) != 1 {
		t.Fatalf("want 1 diff, got %+v", result.Diffs)
	}
	diff := result.Diffs[0]
	// 读数（人工复核用）：真实 unified diff 正文原样落在这里，形如
	//   --- a/a.txt / +++ b/a.txt / @@ -1 +1 @@ / -a / +changed
	t.Logf("path=%s origin=%s lines=%d bytes=%d truncated=%v binary=%v\n%s",
		diff.Path, diff.Origin, diff.Lines, diff.Bytes, diff.Truncated, diff.Binary, diff.Text)
	if diff.Origin != dto.DiffOriginHead {
		t.Fatalf("origin = %q, want head", diff.Origin)
	}
	if !strings.Contains(diff.Text, "-a") || !strings.Contains(diff.Text, "+changed") {
		t.Fatalf("unified diff body missing hunks:\n%s", diff.Text)
	}
	if diff.Truncated || diff.Binary {
		t.Fatalf("small text diff must not be truncated/binary: %+v", diff)
	}
	if diff.Lines == 0 || diff.Bytes == 0 {
		t.Fatalf("line/byte counts must be reported: %+v", diff)
	}
	if result.Root == "" {
		t.Fatal("root missing")
	}
}

func TestRepoGitDiffMergesStagedAndUnstaged(t *testing.T) {
	root := newChangesTestRepo(t)
	writeFile(t, root, "a.txt", "staged-line")
	runGitChanges(t, root, "add", "a.txt")
	writeFile(t, root, "a.txt", "staged-line\nworktree-line")

	result, err := NewRepo().GitDiff(root, diffQuery("a.txt"))
	if err != nil {
		t.Fatalf("GitDiff: %v", err)
	}
	if len(result.Diffs) != 1 {
		t.Fatalf("want 1 diff, got %+v", result.Diffs)
	}
	// 基准是 HEAD：暂存与未暂存两处改动合成一条"这个文件相对上次提交变了什么"。
	text := result.Diffs[0].Text
	if !strings.Contains(text, "staged-line") || !strings.Contains(text, "worktree-line") {
		t.Fatalf("diff against HEAD must include both sides:\n%s", text)
	}
	if strings.Count(text, "diff --git") != 1 {
		t.Fatalf("one file must produce one section:\n%s", text)
	}
}

func TestRepoGitDiffUntrackedFileHasEmptyBaseline(t *testing.T) {
	root := newChangesTestRepo(t)
	writeFile(t, root, "brand-new 中文.txt", "hello\nworld")

	result, err := NewRepo().GitDiff(root, diffQuery("brand-new 中文.txt"))
	if err != nil {
		t.Fatalf("GitDiff: %v", err)
	}
	if len(result.Diffs) != 1 {
		t.Fatalf("want 1 diff, got %+v", result.Diffs)
	}
	diff := result.Diffs[0]
	if diff.Origin != dto.DiffOriginUntracked {
		t.Fatalf("origin = %q, want untracked", diff.Origin)
	}
	if !strings.Contains(diff.Text, "+hello") || !strings.Contains(diff.Text, "+world") {
		t.Fatalf("untracked file must diff against the empty baseline:\n%s", diff.Text)
	}
}

// TestRepoGitDiffUntrackedWithOldPathKeepsTheCardAlive 钉住一条会整批翻车的形状：
// 未跟踪文件被调用方同时带上 OldPath（例如重命名条目在两份元数据之间对不齐）。
// `--no-index` 只吃两个路径，第三条会被当成 pathspec 限制 → git 以 usage 错误
// （exit 129）退出 → 这条错误升级成 Result.Error → 整张审批卡渲染成错误态。
// 未跟踪文件的基准是空文件，旧路径在这里没有意义，必须丢掉而不是拼进 argv。
func TestRepoGitDiffUntrackedWithOldPathKeepsTheCardAlive(t *testing.T) {
	root := newChangesTestRepo(t)
	writeFile(t, root, "fresh.txt", "only-new-side")

	query := dto.WorkspaceDiffQuery{Targets: []dto.WorkspaceDiffTarget{{
		Path:    "fresh.txt",
		OldPath: "gone.txt",
	}}}
	result, err := NewRepo().GitDiff(root, query)
	if err != nil {
		t.Fatalf("GitDiff: %v", err)
	}
	if result.Error != "" {
		t.Fatalf("untracked+old_path must not fail the whole batch: %s", result.Error)
	}
	if len(result.Diffs) != 1 {
		t.Fatalf("want 1 diff, got %+v", result.Diffs)
	}
	diff := result.Diffs[0]
	if diff.Origin != dto.DiffOriginUntracked {
		t.Fatalf("origin = %q, want untracked", diff.Origin)
	}
	// 旧路径没参与比较，就不能回显（"← gone.txt"会让人以为这次是改名）。
	if diff.OldPath != "" {
		t.Fatalf("untracked diff must not echo an uncompared old path: %+v", diff)
	}
	if !strings.Contains(diff.Text, "+only-new-side") {
		t.Fatalf("untracked body missing:\n%s", diff.Text)
	}
	t.Logf("readout: 未跟踪文件 + old_path → error=%q、展示 %d 条、正文含 %q",
		result.Error, len(result.Diffs), "+only-new-side")
}

func TestRepoGitDiffRenameUsesBothPaths(t *testing.T) {
	root := newChangesTestRepo(t)
	runGitChanges(t, root, "mv", "sub/inner.txt", "sub/renamed.txt")

	// 只给新路径时 git 读成"新增"；两侧都给才配得上对——这就是 OldPath 存在的理由。
	query := dto.WorkspaceDiffQuery{Targets: []dto.WorkspaceDiffTarget{{
		Path:    "sub/renamed.txt",
		OldPath: "sub/inner.txt",
	}}}
	result, err := NewRepo().GitDiff(root, query)
	if err != nil {
		t.Fatalf("GitDiff: %v", err)
	}
	if len(result.Diffs) != 1 {
		t.Fatalf("want 1 diff, got %+v", result.Diffs)
	}
	diff := result.Diffs[0]
	if diff.OldPath != "sub/inner.txt" {
		t.Fatalf("old path must be echoed: %+v", diff)
	}
	if !strings.Contains(diff.Text, "rename") && !strings.Contains(diff.Text, "similarity index") {
		t.Fatalf("rename must be paired, not read as add+delete:\n%s", diff.Text)
	}
}

func TestRepoGitDiffFiltersSensitivePathAndCountsIt(t *testing.T) {
	root := newChangesTestRepo(t)
	writeFile(t, root, "accounts.yaml", "secret-v1")
	runGitChanges(t, root, "add", "accounts.yaml")
	runGitChanges(t, root, "commit", "-qm", "track config")
	writeFile(t, root, "accounts.yaml", "secret-v2")
	writeFile(t, root, "visible.txt", "v")

	result, err := NewRepo().GitDiff(root, diffQuery("visible.txt", "accounts.yaml"))
	if err != nil {
		t.Fatalf("GitDiff: %v", err)
	}
	// 敏感文件被既有可见性边界拦住：不展示正文、也不出现在 Diffs 里……
	if len(result.Diffs) != 1 || result.Diffs[0].Path != "visible.txt" {
		t.Fatalf("sensitive path must not be diffed: %+v", result.Diffs)
	}
	// ……但**计入 Filtered**：面板据此显式告知"另有 1 条未展示"，不静默省略。
	if result.Filtered != 1 {
		t.Fatalf("Filtered = %d, want 1", result.Filtered)
	}
	t.Logf("readout: 请求 2 条 → 展示 %d 条（%s），filtered=%d（敏感路径 accounts.yaml 被既有边界拦住，面板写「另有 %d 条未展示」）",
		len(result.Diffs), result.Diffs[0].Path, result.Filtered, result.Filtered)
	for _, diff := range result.Diffs {
		if strings.Contains(strings.ToLower(diff.Path), "accounts.yaml") || strings.Contains(diff.Text, "secret-v2") {
			t.Fatalf("sensitive content leaked: %+v", diff)
		}
	}
}

func TestRepoGitDiffFiltersPathOutsideWorkspace(t *testing.T) {
	root := newChangesTestRepo(t)
	writeFile(t, root, "a.txt", "changed")
	subRoot := filepath.Join(root, "sub")
	writeFile(t, root, "sub/nested/leaf.txt", "n")

	// 工作区根是子目录：路径以工作区根为基准，子树内的改动照常给 diff。
	result, err := NewRepo().GitDiff(subRoot, diffQuery("nested/leaf.txt"))
	if err != nil {
		t.Fatalf("GitDiff: %v", err)
	}
	if len(result.Diffs) != 1 || result.Diffs[0].Path != "nested/leaf.txt" {
		t.Fatalf("sub-tree path must be diffed: %+v", result)
	}

	// 逃逸根（`..`）与绝对路径都落在工作区根之外：拦住并计入 Filtered。
	for _, path := range []string{"../a.txt", filepath.Join(root, "a.txt")} {
		escape, err := NewRepo().GitDiff(subRoot, diffQuery(path))
		if err != nil {
			t.Fatalf("GitDiff(%q): %v", path, err)
		}
		if len(escape.Diffs) != 0 || escape.Filtered != 1 {
			t.Fatalf("path %q outside the workspace root must be filtered: %+v", path, escape)
		}
	}
}

func TestRepoGitDiffClipsAtLineLimitOnLineBoundary(t *testing.T) {
	root := newChangesTestRepo(t)
	var builder strings.Builder
	for index := 0; index < 400; index++ {
		builder.WriteString("line-")
		builder.WriteString(strings.Repeat("x", 4))
		builder.WriteString("\n")
	}
	writeFile(t, root, "big.txt", builder.String())
	runGitChanges(t, root, "add", "big.txt")

	query := diffQuery("big.txt")
	query.LimitLines = 5
	result, err := NewRepo().GitDiff(root, query)
	if err != nil {
		t.Fatalf("GitDiff: %v", err)
	}
	if len(result.Diffs) != 1 {
		t.Fatalf("want 1 diff, got %+v", result.Diffs)
	}
	diff := result.Diffs[0]
	if !diff.Truncated {
		t.Fatalf("hitting the line limit must set Truncated: %+v", diff)
	}
	if diff.Lines != 5 {
		t.Fatalf("Lines = %d, want 5 (the effective budget)", diff.Lines)
	}
	// 裁剪点落在行边界上：正文以换行收尾，不会出现半行补丁。
	if !strings.HasSuffix(diff.Text, "\n") {
		t.Fatalf("clipped diff must end on a line boundary:\n%q", diff.Text)
	}
	if strings.Count(diff.Text, "\n") != 5 {
		t.Fatalf("want exactly 5 lines, got %d:\n%s", strings.Count(diff.Text, "\n"), diff.Text)
	}
	t.Logf("readout: line budget=5 → lines=%d bytes=%d truncated=%v；正文末尾仍落在行边界：%q",
		diff.Lines, diff.Bytes, diff.Truncated, diff.Text)
}

func TestRepoGitDiffClipsAtByteLimit(t *testing.T) {
	root := newChangesTestRepo(t)
	var builder strings.Builder
	for index := 0; index < 2000; index++ {
		builder.WriteString("payload-line-payload-line\n")
	}
	writeFile(t, root, "long.txt", builder.String())
	runGitChanges(t, root, "add", "long.txt")

	query := diffQuery("long.txt")
	query.LimitBytes = 200
	result, err := NewRepo().GitDiff(root, query)
	if err != nil {
		t.Fatalf("GitDiff: %v", err)
	}
	diff := result.Diffs[0]
	if !diff.Truncated {
		t.Fatalf("hitting the byte limit must set Truncated: %+v", diff)
	}
	if int64(diff.Bytes) > 200 {
		t.Fatalf("bytes = %d must stay within the byte budget", diff.Bytes)
	}
	if diff.Text != "" && !strings.HasSuffix(diff.Text, "\n") {
		t.Fatalf("byte-clipped diff must end on a line boundary:\n%q", diff.Text)
	}
}

func TestRepoGitDiffDetectsBinary(t *testing.T) {
	root := newChangesTestRepo(t)
	writeFile(t, root, "blob.bin", "abc\x00def")
	runGitChanges(t, root, "add", "blob.bin")

	result, err := NewRepo().GitDiff(root, diffQuery("blob.bin"))
	if err != nil {
		t.Fatalf("GitDiff: %v", err)
	}
	diff := result.Diffs[0]
	if !diff.Binary {
		t.Fatalf("binary payload must be reported as Binary: %+v", diff)
	}
}

func TestRepoGitDiffWithoutCommitsUsesIndexBaseline(t *testing.T) {
	root := t.TempDir()
	runGitChanges(t, root, "init", "-q", "-b", "main")
	runGitChanges(t, root, "config", "user.email", "test@example.com")
	runGitChanges(t, root, "config", "user.name", "Test Dev")
	writeFile(t, root, "first.txt", "hello")
	runGitChanges(t, root, "add", "first.txt")

	result, err := NewRepo().GitDiff(root, diffQuery("first.txt"))
	if err != nil {
		t.Fatalf("GitDiff: %v", err)
	}
	if len(result.Diffs) != 1 {
		t.Fatalf("want 1 diff, got %+v", result)
	}
	diff := result.Diffs[0]
	if diff.Origin != dto.DiffOriginIndex {
		t.Fatalf("origin = %q, want index (no HEAD yet)", diff.Origin)
	}
	if !strings.Contains(diff.Text, "+hello") {
		t.Fatalf("index-baseline diff must show the staged content:\n%s", diff.Text)
	}
}

func TestRepoGitDiffUnchangedFileGivesEmptyBody(t *testing.T) {
	root := newChangesTestRepo(t)
	result, err := NewRepo().GitDiff(root, diffQuery("a.txt"))
	if err != nil {
		t.Fatalf("GitDiff: %v", err)
	}
	if len(result.Diffs) != 1 {
		t.Fatalf("want 1 entry even when nothing changed: %+v", result)
	}
	if result.Diffs[0].Text != "" || result.Diffs[0].Lines != 0 {
		t.Fatalf("unchanged file must give an empty body (not a fabricated one): %+v", result.Diffs[0])
	}
}

func TestRepoGitDiffRejectsBadInput(t *testing.T) {
	root := newChangesTestRepo(t)
	if _, err := NewRepo().GitDiff("", diffQuery("a.txt")); err == nil {
		t.Fatal("empty root must be a Go error")
	}
	if _, err := NewRepo().GitDiff(root, dto.WorkspaceDiffQuery{}); err == nil {
		t.Fatal("empty target list must be a Go error")
	}
}

func TestRepoGitDiffNonGitDirReturnsErrorPayload(t *testing.T) {
	result, err := NewRepo().GitDiff(t.TempDir(), diffQuery("a.txt"))
	if err != nil {
		t.Fatalf("non-git dir must not be a Go error: %v", err)
	}
	if result.Error == "" {
		t.Fatal("expected a display message for a non-git directory")
	}
}

func TestRepoGitDiffCapsTargets(t *testing.T) {
	root := newChangesTestRepo(t)
	paths := make([]string, 0, dto.DiffMaxTargets+3)
	for index := 0; index < dto.DiffMaxTargets+3; index++ {
		path := "cap-" + strings.Repeat("x", index+1) + ".txt"
		writeFile(t, root, path, "x")
		paths = append(paths, path)
	}
	result, err := NewRepo().GitDiff(root, diffQuery(paths...))
	if err != nil {
		t.Fatalf("GitDiff: %v", err)
	}
	if len(result.Diffs) != dto.DiffMaxTargets {
		t.Fatalf("diffs = %d, want the %d target cap", len(result.Diffs), dto.DiffMaxTargets)
	}
	if !result.Truncated {
		t.Fatal("exceeding the target cap must be marked Truncated")
	}
}
