package registry

import (
	"context"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"testing"

	"github.com/RedHuang-0622/Seele/types"
	"github.com/RedHuang-0622/seelex/internal/model"
)

func planTool(name string) types.Tool {
	return types.Tool{Type: "function", Function: types.ToolFunction{Name: name}}
}

// TestPolicyHidesComputerInputToolsFromSubagents 验证 computer use 的输入注入
// 只归主代理：并行子代理共享同一块桌面，同时注入输入会互相打断；观察类工具
// （截图/窗口枚举/等待）对子代理保持可见。
func TestPolicyHidesComputerInputToolsFromSubagents(t *testing.T) {
	policy := NewPolicy(PolicyDeps{})
	subCtx := dto.WithSceneScope(context.Background(), dto.SceneScope{SceneID: "s1", Role: model.RoleSubAgent})
	got := policy.Filter(subCtx, []types.Tool{
		planTool("computer_screenshot"), planTool("computer_windows"),
		planTool("computer_scroll_targets"), planTool("computer_wait"),
		planTool("computer_click"), planTool("computer_move"), planTool("computer_drag"),
		planTool("computer_scroll"), planTool("computer_type"), planTool("computer_keys"),
		planTool("computer_focus"), planTool("bash"),
	})
	want := []string{"computer_screenshot", "computer_windows", "computer_scroll_targets", "computer_wait", "bash"}
	if len(got) != len(want) {
		t.Fatalf("子代理可见工具 = %v, want %v", names(got), want)
	}
	for index, name := range want {
		if got[index].Function.Name != name {
			t.Fatalf("子代理可见工具 = %v, want %v", names(got), want)
		}
	}

	// 主代理：整族可见（权限门控另行把关）。
	mainGot := policy.Filter(context.Background(), []types.Tool{
		planTool("computer_click"), planTool("computer_type"), planTool("bash"),
	})
	if len(mainGot) != 3 {
		t.Fatalf("主代理可见工具 = %v, want 全部可见", names(mainGot))
	}
}

// TestPolicyHidesCompactContextFromSubagents 验证 compact_context 对子代理不可见：
// 它压缩的是共享会话的 provider 历史（会话级单例状态），并行子代理同时压缩会
// 互相改写主会话上下文。主代理保持可见（权限门控另行把关）。
func TestPolicyHidesCompactContextFromSubagents(t *testing.T) {
	policy := NewPolicy(PolicyDeps{})
	subCtx := dto.WithSceneScope(context.Background(), dto.SceneScope{SceneID: "s1", Role: model.RoleSubAgent})
	got := policy.Filter(subCtx, []types.Tool{
		planTool("compact_context"), planTool("read_tool_result"), planTool("bash"),
	})
	if len(got) != 2 || got[0].Function.Name != "read_tool_result" || got[1].Function.Name != "bash" {
		t.Fatalf("子代理可见工具 = %v, want read_tool_result + bash", names(got))
	}
	mainGot := policy.Filter(context.Background(), []types.Tool{planTool("compact_context")})
	if len(mainGot) != 1 {
		t.Fatalf("主代理应可见 compact_context，得到 %v", names(mainGot))
	}
}

func TestPolicyFiltersSubagentExcludedAndGoalTools(t *testing.T) {
	policy := NewPolicy(PolicyDeps{
		GoalSkillActive: func() bool { return false },
		PluginFilter:    func(ts []types.Tool) []types.Tool { return ts },
	})
	ctx := dto.WithSceneScope(context.Background(), dto.SceneScope{SceneID: "s1", Role: model.RoleSubAgent})
	got := policy.Filter(ctx, []types.Tool{
		planTool("task_complete"),
		planTool("switch_plugin"), planTool("switch_mode"), planTool("skill_activate"),
		planTool("bash"),
	})
	if len(got) != 2 || got[0].Function.Name != "skill_activate" || got[1].Function.Name != "bash" {
		t.Fatalf("subagent visible tools = %v, want skill_activate + bash", names(got))
	}

	mainCtx := context.Background()
	gotMain := policy.Filter(mainCtx, []types.Tool{planTool("read_plan"), planTool("bash")})
	if len(gotMain) != 2 {
		t.Fatalf("main tools = %v, want read_plan + bash（历史 Plan 只读工具仍可用）", names(gotMain))
	}
}

// TestPolicyGoalToolsGatedByGoalActive 验证 goal 工具门控：
// `goal_begin`（发球）与 `goal_done`（收口）**始终可见**——收口工具被藏起来的
// 代价是目标停不下来，这个不对称决定它不能跟着"投影里有没有活跃 goal"走；
// 其余 goal 工具在治理激活后可见；子代理一律不可见。
func TestPolicyGoalToolsGatedByGoalActive(t *testing.T) {
	inactive := NewPolicy(PolicyDeps{GoalSkillActive: func() bool { return false }})
	mainCtx := context.Background()
	got := inactive.Filter(mainCtx, []types.Tool{
		planTool("goal_begin"), planTool("goal_update"), planTool("goal_status"),
		planTool("goal_done"), planTool("bash"),
	})
	if len(got) != 3 || got[0].Function.Name != "goal_begin" ||
		got[1].Function.Name != "goal_done" || got[2].Function.Name != "bash" {
		t.Fatalf("goal-inactive main tools = %v, want goal_begin + goal_done + bash", names(got))
	}
	active := NewPolicy(PolicyDeps{GoalActive: func() bool { return true }})
	got = active.Filter(mainCtx, []types.Tool{
		planTool("goal_begin"), planTool("goal_status"), planTool("goal_done"), planTool("bash"),
	})
	if len(got) != 4 {
		t.Fatalf("goal-active main tools = %v, want goal_begin/goal_status/goal_done/bash", names(got))
	}
	subCtx := dto.WithSceneScope(context.Background(), dto.SceneScope{SceneID: "s1", Role: model.RoleSubAgent})
	got = active.Filter(subCtx, []types.Tool{planTool("goal_begin"), planTool("goal_done"), planTool("bash")})
	if len(got) != 1 || got[0].Function.Name != "bash" {
		t.Fatalf("subagent must never see goal tools = %v", names(got))
	}
}

func names(ts []types.Tool) []string {
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		out = append(out, t.Function.Name)
	}
	return out
}
