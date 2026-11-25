package assemble

// runtime_teamwork_git_init_test.go — teammate 开启 teamwork 时的项目 Git 初始化。
//
// 用户判据：已绑定项目根不是 Git 仓库时，`team_plan` 先初始化仓库并建立可
// 派生 worktree 的基线提交；已有仓库不得被改 HEAD。
// 反向判据（2026-11-25 事故）：工作区根不是仓库、但它下面已经有一个仓库时，
// 必须在根上**拒绝**初始化——否则 `git add` 会把整棵树提交进基线。

import (
	"context"
	"errors"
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

// TestTeamPlanRefusesWorkspaceRootThatOnlyContainsRepository 钉住 2026-11-25 事故的入口侧：
// 工作区根不是仓库、而真正的仓库在它下面的子目录里时，`team_plan` 必须失败并在错误里
// 点名那个真仓库；不得在工作区根上初始化第二个仓库、更不得把整棵树提交进基线。
func TestTeamPlanRefusesWorkspaceRootThatOnlyContainsRepository(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()

	outer := t.TempDir()
	inner := filepath.Join(outer, "FashMaker")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := worktree.GitRunner(inner, "init"); err != nil {
		t.Fatalf("git init 真仓库: %v", err)
	}
	if err := os.WriteFile(filepath.Join(outer, "junk.txt"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runtime.BindProjectRoot(outer); err != nil {
		t.Fatalf("BindProjectRoot: %v", err)
	}
	st := &memPlanStore{}
	if err := runtime.SetTeamworkBackend(teamworkTestBackend(st, "s-git-nested")); err != nil {
		t.Fatalf("SetTeamworkBackend: %v", err)
	}
	ctx := seeletelemetry.WithSessionID(context.Background(), "s-git-nested")
	_, err := runtime.teamPlanHandler(ctx, `{
		"team_id":"git-nested",
		"milestones":[{"id":"m-1","name":"init"}],
		"members":[{"role":"exec"}]
	}`)
	if err == nil {
		t.Fatalf("工作区根下面已有仓库时，team_plan 必须失败")
	}
	if !errors.Is(err, worktree.ErrRepositoryRootMismatch) {
		t.Fatalf("必须是 ErrRepositoryRootMismatch，实际: %v", err)
	}
	if !strings.Contains(err.Error(), inner) {
		t.Fatalf("错误必须点名真仓库 %s，实际: %v", inner, err)
	}
	if _, statErr := os.Stat(filepath.Join(outer, ".git")); statErr == nil {
		t.Fatalf("工作区根不得被初始化成 Git 仓库")
	}
	if len(st.plans) != 0 {
		t.Fatalf("基线不成立时不得落盘计划，实际落盘 %d 条", len(st.plans))
	}
}
