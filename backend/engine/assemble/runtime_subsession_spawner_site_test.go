package assemble

// runtime_subsession_spawner_site_test.go —— 委派路径的现场解析（WP-6 F1/F2）。
//
// 契约（workunit.SubsessionSpawnRequest.Worktree 原文）："现场**绝对路径**（空 = 无现场，
// 落主会话项目根）"。进程内路径早已兑现（bindWorkerProjectRoot → workItemScenePath →
// 主会话根回落）；委派路径曾把 teamwork 域的**指派名**（`seelex/<role>[-<item>]`）原样
// 传下去 → spec 的 site.worktree 不是绝对路径 → 子进程 boot 校验拒绝（exit=2），
// worktree 模式的 teammate 因此必败（WP-4 第三轮实机证据）。
//
// 判据唯一（AGENTS.md §8）：本用例同时钉住"委派 spec 的现场"与"进程内绑根落点"
// 是**同一份**——同一 WorkerRequest 跑两条路，路径必须逐字相同。

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/multiagent/teamwork"
)

func TestDelegatedSiteWorktreeIsAbsoluteWorkItemScene(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()
	repo := setupGitRepo(t)
	if err := runtime.BindProjectRoot(repo); err != nil {
		t.Fatal(err)
	}

	binding := workItemBinding("sess-main", "exec", "wi-a")
	bound, err := runtime.BindWorkspace(context.Background(), binding)
	if err != nil {
		t.Fatalf("建现场: %v", err)
	}

	// 派发载荷形状（teamwork 域的既有形状）：Worktree 带的是**指派名**。
	request := teamwork.WorkerRequest{
		MainSessionID: "sess-main",
		Role:          "exec",
		RoleSessionID: binding.SessionID,
		WorkItemID:    "wi-a",
		Worktree:      bound.Worktree,
	}
	got := runtime.workerSiteWorktree(request, "sess-main")
	if got == "" {
		t.Fatal("委派现场不得为空（worktree 注册表里有这件事的现场）")
	}
	if !filepath.IsAbs(got) {
		t.Fatalf("委派现场必须是绝对路径（spec 校验钉死这一条）：got=%q", got)
	}
	if !strings.EqualFold(filepath.Clean(got), filepath.Clean(bound.Path)) {
		t.Fatalf("委派现场必须与注册表路径一致：got=%q want=%q", got, bound.Path)
	}

	// 跨实现一致性：同一请求走进程内绑根，落点必须与委派现场逐字相同。
	runtime.bindWorkerProjectRoot("sess-main", request)
	if inProcess := runtime.projectScope.RootFor(binding.SessionID); !strings.EqualFold(filepath.Clean(inProcess), filepath.Clean(got)) {
		t.Fatalf("进程内与委派两条路的现场必须是同一份：in-process=%q delegated=%q", inProcess, got)
	}
}

func TestDelegatedSiteWorktreeFallsBackToMainRoot(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()
	repo := setupGitRepo(t)
	if err := runtime.BindProjectRoot(repo); err != nil {
		t.Fatal(err)
	}

	// workspace=main（批准后的显式选择）：无 worktree 现场 → 主会话项目根
	// （契约原文"空 = 无现场，落主会话项目根"；子进程没有任何别的渠道知道主根）。
	request := teamwork.WorkerRequest{
		MainSessionID: "sess-main",
		Role:          "exec",
		RoleSessionID: "sess-main-exec",
		WorkItemID:    "wi-b",
		Worktree:      "",
		WorkspaceMode: "main",
	}
	got := runtime.workerSiteWorktree(request, "sess-main")
	want := runtime.projectScope.RootFor("sess-main")
	if want == "" {
		t.Fatal("主会话根未绑定，用例前置不成立")
	}
	if got == "" {
		t.Fatal("main 模式的委派现场不得为空（子进程靠它绑工具根）")
	}
	if !strings.EqualFold(filepath.Clean(got), filepath.Clean(want)) {
		t.Fatalf("无现场必须回落主会话项目根：got=%q want=%q", got, want)
	}
}
