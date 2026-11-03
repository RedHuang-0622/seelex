package assemble

// worker_scene_binding_test.go —— 「现场按 Work Item 绑定，成员不持有 worktree」的宿主级守卫。
//
// 口径（用户决定）：**团队成员不持有 worktree，持有 Work Item；work item 持有 worktree**。
// 落到这一层就是一句：worker 回合开始时的绑根只认**这件事的现场**（注册键
// `<role>-<item>`，见 teamwork.SceneNodeID）。没有现场就绑主会话根，并留一条可见痕迹
// （`noteSceneFallback`：一条进程日志 + 一条 B 类摘要）——**静默回退是这条路上一次
// 的病灶**（"worktree 的归属总是去到 main"，且事后查不出是哪一轮、哪件事）。
//
// 四条用例：
//   - 真现场存在 → 角色会话的工具根就是现场路径，且不落"缺现场"痕迹；
//   - 真现场不存在 → 绑主会话根 + 一条 kind=scene 的痕迹（点名 item）；
//   - 盘上只有**角色级**现场（老口径 `seelex/<role>`）→ 不认它，仍绑主会话根 + 留痕；
//   - 装配层会话根解析：未绑定会话回主会话根而不是空串。

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/multiagent/teamwork"
)

// sceneTraceEvent 是一条"缺现场"痕迹的读数（只取用例要断言的那几栏）。
type sceneTraceEvent struct{ Kind, Name, Detail, NodeID string }

// sceneTrace 返回最近一条"缺现场"痕迹（无 = false）。
func sceneTrace(t *testing.T, runtime *Runtime) (sceneTraceEvent, bool) {
	t.Helper()
	summaries := runtime.summaryLog.Summaries()
	for index := len(summaries) - 1; index >= 0; index-- {
		if summaries[index].Kind != "scene" {
			continue
		}
		event := summaries[index]
		return sceneTraceEvent{Kind: event.Kind, Name: event.Name, Detail: event.Detail, NodeID: event.NodeID}, true
	}
	return sceneTraceEvent{}, false
}

func TestWorkerBindsWorkItemSceneWhenItExists(t *testing.T) {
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
	if bound.Path == "" {
		t.Fatal("真实 git 仓库里必须建出 Work Item 现场")
	}

	// 派发时的载荷形状（coordinator 派生）：Role/RoleSessionID/WorkItemID/Worktree 齐备。
	request := teamwork.WorkerRequest{
		MainSessionID: "sess-main",
		Role:          "exec",
		RoleSessionID: binding.SessionID,
		WorkItemID:    "wi-a",
		Worktree:      bound.Worktree,
	}
	runtime.bindWorkerProjectRoot("sess-main", request)

	got := runtime.projectScope.RootFor(binding.SessionID)
	if !strings.EqualFold(filepath.Clean(got), filepath.Clean(bound.Path)) {
		t.Fatalf("teammate 工具根必须落在**这件事的现场**：\n got  = %q\n want = %q\n main = %q",
			got, bound.Path, repo)
	}
	// 现场在 = 没有降级，不得留"缺现场"痕迹（否则痕迹本身就失去信号价值）。
	if trace, ok := sceneTrace(t, runtime); ok {
		t.Fatalf("现场存在时不得记缺现场痕迹：%+v", trace)
	}
}

func TestWorkerBindsMainRootWhenWorkItemSceneMissingAndLeavesTrace(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()
	repo := setupGitRepo(t)
	if err := runtime.BindProjectRoot(repo); err != nil {
		t.Fatal(err)
	}

	// 这件事只被派发、现场没建出来（workspace=main 已批准 / 现场建失败后重派等）。
	// 载荷里的指派名照旧是 `seelex/<role>-<item>`，注册表里没有这个键。
	request := teamwork.WorkerRequest{
		MainSessionID: "sess-main",
		Role:          "exec",
		RoleSessionID: "sess-main-t-team-exec-wi-ghost",
		WorkItemID:    "wi-ghost",
		Worktree:      teamwork.WorkItemWorktreeName("exec", "wi-ghost"),
	}
	runtime.bindWorkerProjectRoot("sess-main", request)

	got := runtime.projectScope.RootFor(request.RoleSessionID)
	if !strings.EqualFold(filepath.Clean(got), filepath.Clean(repo)) {
		t.Fatalf("无现场时必须绑**主会话根**：\n got  = %q\n want = %q", got, repo)
	}
	// 回退不静默：一条 kind=scene 的痕迹，点名是哪件事。
	trace, ok := sceneTrace(t, runtime)
	if !ok {
		t.Fatal("无现场时的回退必须留痕（诊断事件/日志），不许静默")
	}
	if trace.Name != "worktree_fallback" || !strings.Contains(trace.Detail, "wi-ghost") {
		t.Fatalf("痕迹必须点明这是回退且点名工作项：%+v", trace)
	}
	if trace.NodeID != teamwork.SceneNodeID("exec", "wi-ghost") {
		t.Fatalf("痕迹的节点 = %q，want %q（按现场名可检索）",
			trace.NodeID, teamwork.SceneNodeID("exec", "wi-ghost"))
	}
}

func TestWorkerIgnoresTeammateLevelScene(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()
	repo := setupGitRepo(t)
	if err := runtime.BindProjectRoot(repo); err != nil {
		t.Fatal(err)
	}

	// 盘上确实有一份**角色级**现场（老口径 teammate 现场，nodeID = 角色名）。
	teammateScene := runtime.worktreeMgr.BeginNamed("exec")
	if teammateScene == nil || strings.TrimSpace(teammateScene.Path) == "" {
		t.Fatal("前置：真实 git 仓库里应能建出角色级现场")
	}

	// 老口径派发（无 WorkItemID，指派名 `seelex/exec`）：成员**不持有** worktree。
	request := teamwork.WorkerRequest{
		MainSessionID: "sess-main",
		Role:          "exec",
		RoleSessionID: "sess-main-t-team-exec",
		Worktree:      teamwork.TeammateWorktreeName("exec"),
	}
	runtime.bindWorkerProjectRoot("sess-main", request)

	got := runtime.projectScope.RootFor(request.RoleSessionID)
	if strings.EqualFold(filepath.Clean(got), filepath.Clean(teammateScene.Path)) {
		t.Fatalf("角色级现场不得被 worker 回合认走（成员不持有 worktree）：root = %q", got)
	}
	if !strings.EqualFold(filepath.Clean(got), filepath.Clean(repo)) {
		t.Fatalf("无 Work Item 现场时应绑主会话根：\n got  = %q\n want = %q", got, repo)
	}
	if trace, ok := sceneTrace(t, runtime); !ok || trace.Name != "worktree_fallback" {
		t.Fatalf("退回主会话根必须留痕：%+v ok=%v", trace, ok)
	}
}

// TestProjectRootForSessionFallsBackToMainRoot 钉住装配层给 worktree 管理器的会话根解析：
// **未绑定的会话回主会话根，而不是空串**（与 worktree 包的两级回退配套）。
func TestProjectRootForSessionFallsBackToMainRoot(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()
	repo := setupGitRepo(t)
	if err := runtime.BindProjectRoot(repo); err != nil {
		t.Fatal(err)
	}

	if got := runtime.ProjectRootForSession("sess-never-bound"); !strings.EqualFold(filepath.Clean(got), filepath.Clean(repo)) {
		t.Fatalf("未绑定会话的会话根 = %q，want 主会话根 %q（空串会让下层的两级回退在第一级就失明）", got, repo)
	}

	// 绑了自己的根就用自己的（第一级优先），不被主会话根盖掉。
	other := setupGitRepo(t)
	if err := runtime.BindProjectRootFor("sess-other", other); err != nil {
		t.Fatal(err)
	}
	if got := runtime.ProjectRootForSession("sess-other"); !strings.EqualFold(filepath.Clean(got), filepath.Clean(other)) {
		t.Fatalf("已绑定会话的会话根 = %q，want %q", got, other)
	}
}
