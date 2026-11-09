package assemble

// runtime_teamwork_git_init_test.go — teammate 开启 teamwork 时的项目 Git 初始化。
//
// 用户判据：已绑定项目根不是 Git 仓库时，`team_plan` 先初始化仓库并建立可
// 派生 worktree 的基线提交；已有仓库不得被改 HEAD。

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/tool/worktree"
	seeletelemetry "github.com/RedHuang-0622/seelex/internal/telemetry"
)

func TestTeamPlanInitializesBoundNonGitProjectBeforeWorktree(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()

	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "README.md"), []byte("baseline\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runtime.BindProjectRoot(project); err != nil {
		t.Fatalf("BindProjectRoot: %v", err)
	}
	st := &memPlanStore{}
	if err := runtime.SetTeamworkBackend(teamworkTestBackend(st, "s-git-init")); err != nil {
		t.Fatalf("SetTeamworkBackend: %v", err)
	}
	ctx := seeletelemetry.WithSessionID(context.Background(), "s-git-init")
	if _, err := runtime.teamPlanHandler(ctx, `{
		"team_id":"git-init",
		"milestones":[{"id":"m-1","name":"init"}],
		"members":[{"role":"exec"}]
	}`); err != nil {
		t.Fatalf("team_plan: %v", err)
	}
	if _, err := os.Stat(filepath.Join(project, ".git")); err != nil {
		t.Fatalf("team_plan 后项目根必须是 Git 仓库: %v", err)
	}
	head, err := worktree.GitRunner(project, "rev-parse", "HEAD")
	if err != nil || strings.TrimSpace(head) == "" {
		t.Fatalf("初始化仓库必须有基线提交（worktree add 需要 HEAD）: head=%q err=%v", head, err)
	}
	files, err := worktree.GitRunner(project, "ls-files")
	if err != nil || !strings.Contains(files, "README.md") {
		t.Fatalf("基线提交应包含绑定项目现有文件: files=%q err=%v", files, err)
	}

	bound, err := runtime.BindWorkspace(ctx, workItemBinding("s-git-init", "exec", "wi-1"))
	if err != nil {
		t.Fatalf("初始化后必须能建 teammate worktree: %v", err)
	}
	if _, err := os.Stat(filepath.Join(bound.Path, "README.md")); err != nil {
		t.Fatalf("worktree 必须继承基线文件: %v", err)
	}
}

func TestTeamPlanDoesNotMoveExistingRepositoryHead(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()

	project := setupGitRepo(t)
	if err := runtime.BindProjectRoot(project); err != nil {
		t.Fatalf("BindProjectRoot: %v", err)
	}
	before, err := worktree.GitRunner(project, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	st := &memPlanStore{}
	if err := runtime.SetTeamworkBackend(teamworkTestBackend(st, "s-git-existing")); err != nil {
		t.Fatalf("SetTeamworkBackend: %v", err)
	}
	ctx := seeletelemetry.WithSessionID(context.Background(), "s-git-existing")
	if _, err := runtime.teamPlanHandler(ctx, `{
		"team_id":"git-existing",
		"milestones":[{"id":"m-1","name":"init"}],
		"members":[{"role":"exec"}]
	}`); err != nil {
		t.Fatalf("team_plan: %v", err)
	}
	after, err := worktree.GitRunner(project, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatalf("已有仓库不能被初始化流程改 HEAD：before=%s after=%s", before, after)
	}
}
