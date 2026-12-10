package test

import (
	"context"
	"errors"
	"testing"

	frameworktools "github.com/RedHuang-0622/Seele/tools"
	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	security "github.com/RedHuang-0622/seelex/backend/limit/gate"
	"github.com/RedHuang-0622/seelex/backend/limit/policy"
	seenode "github.com/RedHuang-0622/seelex/backend/tool/node"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	boot "github.com/RedHuang-0622/seelex/boot"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// permission_config_test.go — 权责系统装配面在权限 v2（S2）之后只剩两条：
//
//  1. 工具面里**每一个**注册工具都能被机械归组（旧路由组表仍是可见性/工具面的
//     读面，S3 删除；这条守住"名字漂移"不静默）；
//  2. 被委派执行面（子代理 / 员工）按 **mandate 两旋钮**判定：沙箱内放行、
//     沙箱外结构化拒绝、零审批卡。
//
// 旧的"root 逐工具动作表 / bash args 白名单"用例已删除：它们断言的规则层不再参与
// 判定（`gate()` 已把 Enforcer 置 nil、Judge 从不返回 pass），判定矩阵见
// backend/tool/registry 的 TestJudgeMatrixMainPlane。

// permissionToolNames 是当前注册工具面的全量名单。
// 新工具加入时这份名单与 DefaultPermissionGroupList 一起更新；测试会钉住"不许漏分封"。
var permissionToolNames = []string{
	// ro 读簇
	"read_file", "read_plan", "read_tool_result", "read_compressed_turn", "search_history",
	"grep_search", "glob", "get_time", "web_search",
	"todo_status", "todolist_status", "goal_status",
	"plugins_list", "skills_list", "mcp_list",
	// skill_activate：2026-10-31 从 adm 改档到 ro（读技能目录 + 只改本会话 ActiveSkills）
	"skill_activate",
	// show_files：J-2 agent 请求 GUI 打开待审阅文件（只读浏览档，归 ro 组）
	"show_files",
	"computer_screenshot", "computer_windows", "computer_scroll_targets", "computer_wait",
	// rw 写簇（项目）
	"write_file", "edit_file", "bash",
	"todo_init", "todo_add", "todo_done", "todolist_init", "todolist_add", "todolist_done",
	"task_add", "taskadd", "project_refresh", "plugin_create", "skill_create",
	// 长期记忆：读面（ro）与写入面（rw 项目簇）；2026-10-30 新增
	"memory_read", "memory_search", "memory_write", "memory_delete",
	// subagents_* 只读管理动词：列表与非消费/消费取回。
	"subagents_list", "subagents_output",
	// job_* 四个动词与子代理终止/销项：管理执行体与现场。
	"job_list", "job_output", "job_kill", "job_close", "subagents_kill", "subagents_close",
	// rw 写簇（会话工作台）
	"compact_context",
	// rw 写簇（共享外设）
	"computer_click", "computer_move", "computer_drag", "computer_scroll",
	"computer_type", "computer_keys", "computer_focus",
	// ctl 叫停 loop 簇
	"task_complete", "task_failed", "task_needs_user_decision", "task_check_node",
	"ask_approve", "subagents_dispatch", "subagents_send", "subagents_settle",
	"goal_begin", "goal_update", "goal_done",
	// Goal 计划面与 Subagent 执行面（ctl 簇，旧 team_* alias 已退场）
	"goal_plan", "goal_work", "goal_item", "goal_milestone", "goal_join", "goal_close",
	"subagent_dispatch", "subagent_message", "subagent_context", "subagent_items",
	"subagent_accept", "subagent_fail", "subagent_recover",
	// adm 属主簇
	"switch_plugin", "switch_mode", "plugins_reload", "mcp_create", "mcp_load",
}

// mergedPermissionConfig 复刻组合根的装配：默认权责配置 + config/seele.yaml 覆盖。
func mergedPermissionConfig(t *testing.T) toolspermission.PermissionConfig {
	t.Helper()
	base := policy.DefaultPermissionConfig()
	fileCfg, err := boot.LoadPermissionConfig("config/seele.yaml")
	if err != nil {
		t.Fatalf("boot.LoadPermissionConfig: %v", err)
	}
	return boot.MergePermissionConfig(base, fileCfg)
}

// TestEveryRegisteredToolIsRouted 钉住"任一工具都能被机械归组"：没有未分封漏点，
// 否则子代理侧会把它当成违权直接拒绝，员工侧会变成每次提权。
func TestEveryRegisteredToolIsRouted(t *testing.T) {
	cfg := mergedPermissionConfig(t)
	// 权限 v2 S3a：主体授权表（组 → 位）已删除，只要求分组表仍覆盖全量工具名。
	if len(cfg.Groups) == 0 {
		t.Fatalf("分组表必须已装配：groups=%d", len(cfg.Groups))
	}
	for _, name := range permissionToolNames {
		group, ok := policy.RoutePermissionGroup(cfg.Groups, name)
		if !ok {
			t.Fatalf("%s 未分封：注册工具面出现漏点", name)
		}
		if group.Mode == 0 {
			t.Fatalf("%s 归组 %q 但没有位（mode=0）：位判定会失效", name, group.Name)
		}
	}
}

// TestMergedConfigSubagentAndEmployee 走真实合并配置验收权限 v2（S2）的**被委派面**：
// 沙箱内放行、沙箱外结构化拒绝，全程零审批卡。
//
// 旧口径（子代理 ctl/adm 断位 → ErrToolNotVisible、员工位缺 → 直接拒绝）随
// "主体 × 组 × 位"退场：判据只剩声明（Effect/Risk/AlwaysAsk）+ 两个旋钮
// （mandate = workspace_write × never + worktree 根）。能力面收窄仍由
// tools.Policy 的可见性投影承担，**判定**只认沙箱边界。
func TestMergedConfigSubagentAndEmployee(t *testing.T) {
	cfg := mergedPermissionConfig(t)
	root := t.TempDir()
	scope := security.NewProjectScope()
	// 进程默认根 + 子代理会话根：未显式绑定的会话（员工回合在测试里没有绑定）回退默认根。
	if err := scope.Bind(root); err != nil {
		t.Fatalf("绑定项目根: %v", err)
	}
	if err := scope.BindFor("sess-sub", root); err != nil {
		t.Fatalf("绑定子代理会话根: %v", err)
	}
	approvals := 0
	gate := &toolreg.PermissionGate{
		SessionFromContext: toolspermission.SessionIDFromContext,
		Paths: toolreg.PathFactsFor(toolreg.Deps{
			ProjectScope: scope,
			SessionKey:   toolspermission.SessionIDFromContext,
		}),
	}
	gate.Set(cfg, func(ctx *toolspermission.ApprovalContext) (*toolspermission.ApprovalResponse, error) {
		approvals++
		return &toolspermission.ApprovalResponse{RequestID: ctx.Request.ID, Choice: "allow"}, nil
	})

	run := func(ctx context.Context, tool, argsJSON string) (int, error) {
		ran := 0
		_, err := gate.Middleware(0)(tool, frameworktools.ToolMeta{},
			frameworktools.HandlerFunc(func(context.Context, string) (string, error) {
				ran++
				return "ok", nil
			})).Execute(ctx, argsJSON)
		return ran, err
	}

	// 子代理：worktree 节点（SceneScope.WorkspaceID = 沙箱根）。
	subCtx := seenode.WithSceneScope(
		toolspermission.WithSessionID(context.Background(), "sess-sub"),
		seenode.SceneScope{SceneID: "node-1", Role: dto.RoleSubAgent, WorkspaceID: root},
	)
	if ran, err := run(subCtx, "write_file", `{"path":"a.txt"}`); err != nil || ran != 1 {
		t.Fatalf("子代理在沙箱内的写应放行：err=%v ran=%d", err, ran)
	}
	for _, tc := range []struct{ tool, argsJSON string }{
		{"write_file", `{"path":"../escape.txt"}`}, // 沙箱根之外
		{"computer_click", `{}`},                   // Desktop 不在 mandate
		{"web_search", `{}`},                       // Net 默认关
		{"memory_delete", `{}`},                    // AlwaysAsk（结构性）
	} {
		ran, err := run(subCtx, tc.tool, tc.argsJSON)
		if err == nil || ran != 0 {
			t.Fatalf("%s: 沙箱外/结构性必须拒绝：err=%v ran=%d", tc.tool, err, ran)
		}
		if !errors.Is(err, frameworktools.ErrPermissionDenied) {
			t.Fatalf("%s: 拒绝必须可归类为权限拒绝，err=%v", tc.tool, err)
		}
		var refusal *toolreg.AccessRefusal
		if !errors.As(err, &refusal) {
			t.Fatalf("%s: 被委派面的拒绝必须是结构化 AccessRefusal，得到 %T", tc.tool, err)
		}
	}
	if approvals != 0 {
		t.Fatalf("执行面零人类审批：approvals=%d, want 0", approvals)
	}

	// 员工（readwrite）：同一条 mandate 判据（派工单携带沙箱档，不再是"员工主体位表"）。
	empCtx := toolreg.WithDelegatedExecution(
		toolspermission.WithSessionID(context.Background(), "role-1"), "worker", dto.ToolPolicyReadWrite)
	if ran, err := run(empCtx, "write_file", `{"path":"a.txt"}`); err != nil || ran != 1 {
		t.Fatalf("员工在沙箱内的写应放行：err=%v ran=%d", err, ran)
	}
	if _, err := run(empCtx, "computer_click", `{}`); err == nil {
		t.Fatal("员工碰共享外设必须被拒绝（mandate 之外）")
	}
	if approvals != 0 {
		t.Fatalf("执行面零人类审批：approvals=%d, want 0", approvals)
	}
}
