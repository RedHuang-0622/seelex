package registry

import (
	"context"
	"fmt"

	"github.com/RedHuang-0622/Seele/types"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// NestedSubagentRejectionError 返回嵌套派生子代理的统一拒绝错误（与进程深度闸共用
// workunit.ErrNestedSubagentForbidden 哨兵）。
func NestedSubagentRejectionError(toolName string) error {
	return fmt.Errorf("%w: tool %q is forbidden inside subagent", workunit.ErrNestedSubagentForbidden, toolName)
}

// PolicyDeps 是可见性策略的跨域闭包（goal skill 激活判定 + 插件过滤 + 员工工具面）。
type PolicyDeps struct {
	GoalSkillActive func() bool
	// GoalActive 报告 goal 治理是否激活（goal skill 激活或有活跃 goal 治理）；
	// 控制 goal 工具族对主代理的可见性（P1 门控）。
	GoalActive   func() bool
	PluginFilter func([]types.Tool) []types.Tool
	// PluginFace 是**带 ctx 的插件收口**（按会话装配）：从 ctx 解析这一轮装配的
	// 插件集合，算出它收窄后的工具面。非 nil 时优先于 PluginFilter（后者是宿主
	// 全局激活态的旧收口，保留给未接装配的宿主与测试桩）。
	//
	// nil = 不做插件收窄（与 PluginFilter nil 同义：原样返回）。
	PluginFace func(ctx context.Context, tools []types.Tool) []types.Tool
	// ToolFace 回答"本次调用的执行面是否允许这个工具的声明副作用"：由
	// backend/tool/registry 的 PermissionGate.ToolFaceForContext 提供。权限 v2
	// （S3a）起它只读**工具声明 + mandate 沙箱**（与 defaultpolicy.Judge 同一张
	// Effect 允许表），不再读主体位/路由组；未被委派的 ctx 一律返回 true。
	// nil = 不做执行面收窄（测试桩 / 未装配权限门的宿主）。
	ToolFace func(ctx context.Context, toolName string) bool
}

// Policy 是 bridge.WithVisibilityPolicy 要求的函数类型策略的实现：
// 子代理（Plan kind:agent 节点）与主代理能力一致——完整工具面 + 插件
// include/exclude 过滤同等生效。第一类例外是操作全局状态的工具（plan 工具族、
// task 终态工具）——并发子代理调用会污染主代理的计划状态 / 错误终结任务。
// Dispatch 侧由 agent/bridge.RegistryRuntime 复核同一策略，隐藏工具返回
// ErrToolNotVisible。
//
// 第二类例外是**被委派执行面**：worker / teammate 的 mandate 把沙箱钉在派工单上
// （readonly → read_only，其余 → workspace_write），工具面按"声明副作用是否被这个
// 沙箱允许"收窄（判据经 PolicyDeps.ToolFace 委托给权限门的 ToolFaceForContext，
// 与 defaultpolicy.Judge 共用 SandboxMode.Allows）。主代理/子代理不受影响。
type Policy struct {
	deps PolicyDeps
}

// NewPolicy 构造可见性策略。
func NewPolicy(deps PolicyDeps) *Policy {
	return &Policy{deps: deps}
}

// Filter 按节点作用域与插件配置过滤可见工具集。
func (p *Policy) Filter(ctx context.Context, tools []types.Tool) []types.Tool {
	if p == nil {
		return tools
	}
	scope := dto.SceneScopeFromContextOrEmpty(ctx)
	filtered := make([]types.Tool, 0, len(tools))
	for _, tool := range tools {
		name := tool.Function.Name
		if scope.SceneID != "" && scope.Role == dto.RoleSubAgent && sceneScopeExcludedTool(name) {
			continue
		}
		// computer use 的输入注入只归主代理：并行子代理共享同一块桌面，
		// 同时注入输入会互相打断（观察类工具不受限）。
		if scope.Role == dto.RoleSubAgent && isComputerInputTool(name) {
			continue
		}
		// goal 工具族的可见性：`goal_begin` 与 `goal_done` **永远可见**。
		//
		// 为什么收口工具不能跟着"有没有活跃 goal"走：这个判定读的是**可见性投影**
		// （`GoalGovernance.Active` / GoalSkillActive），而投影只在回合开始/会话附着
		// 这类时机重发，`application/goal` 的写路径一处都不发。于是 `goal_begin`
		// 之后的一段时间里投影仍是"没有活跃目标"——正好是用户最需要收口的时刻，
		// goal_done 被藏起来，agent 只能继续跑。收口工具的代价是不对称的：
		// 它多露一次的代价是"调用时回一句没有可收口的目标"，它被藏住的代价是
		// **目标停不下来**。这个不对称决定它必须无条件可见。
		if isGoalTool(name) && (scope.Role == dto.RoleSubAgent ||
			(name != "goal_begin" && name != "goal_done" && !p.goalActive())) {
			continue
		}
		// 被委派执行面的工具面（权限 v2 S3a）：按"声明副作用 ∈ mandate 沙箱允许集"
		// 收窄，与 defaultpolicy.Judge 同一张 Effect 允许表——面与判定同源，不再各算
		// 一次位。未被委派的 ctx 由 ToolFace 一律返回 true，不新增限制。
		if p.deps.ToolFace != nil && !p.deps.ToolFace(ctx, name) {
			continue
		}
		filtered = append(filtered, tool)
	}
	// 插件收口（能力轴，最后一道）：按 ctx 装配的集合优先，未接装配时回退到宿主
	// 全局激活态。两条路都只**收窄**——权限面在上面已经算完，插件在这里只做减法，
	// "权限不随插件走"这条硬规则就落在这一行的顺序上。
	if p.deps.PluginFace != nil {
		return p.deps.PluginFace(ctx, filtered)
	}
	if p.deps.PluginFilter != nil {
		return p.deps.PluginFilter(filtered)
	}
	return filtered
}

func (p *Policy) goalSkillActive() bool {
	if p == nil || p.deps.GoalSkillActive == nil {
		return false
	}
	return p.deps.GoalSkillActive()
}

func (p *Policy) goalActive() bool {
	if p == nil {
		return false
	}
	if p.deps.GoalActive != nil && p.deps.GoalActive() {
		return true
	}
	return p.goalSkillActive()
}

// isGoalTool 判断 goal 工具族（goal_begin/goal_done 常显，其余在 goal active 时对主代理可见；子代理整族不可见）。
func isGoalTool(name string) bool {
	switch name {
	case "goal_begin", "goal_update", "goal_status", "goal_done",
		"goal_plan", "goal_work", "goal_item", "goal_milestone", "goal_join", "goal_close":
		return true
	default:
		return false
	}
}

// sceneScopeExcludedTool 判断子代理不可见的全局状态工具：这些工具操作
// runtime/会话级单例状态，并行子代理调用会造成语义冲突。其余工具与主代理
// 一致可见。
//
// 2026-09-08 增补：switch_plugin/switch_mode/skill_activate 在子代理
// ChatStream 持会话锁期间执行时，handler 会同步调 SetSystemPrompt 重入
// 同一会话锁 → 自锁死锁（headless 真实 API 复现：一个子代理 done、另一个
// running 卡死，行 Assignee 停留在 main）。子代理运行面不需要这些控制：
// skill 已由节点装配自动注入，插件/技能切换属于会话/UI 级控制。
func sceneScopeExcludedTool(name string) bool {
	switch name {
	case "task_complete", "task_failed", "task_needs_user_decision",
		"subagents_dispatch", "subagent_dispatch", // 递归派生子代理一律禁止（深度上限 = 1）
		"subagent_message", "subagent_context", "subagent_items",
		"subagent_accept", "subagent_fail", "subagent_recover",
		"agent_list", "agent_get", "agent_create", "agent_update", "agent_delete",
		"switch_plugin", "switch_mode", "skill_activate",
		// compact_context 压缩的是**共享会话**的可变 transcript：子代理并行
		// 执行时压缩会同时改写主会话的 provider 历史，属会话级单例状态。
		"compact_context":
		return true
	default:
		return false
	}
}

// isComputerInputTool 判断 computer use 的输入注入工具：并行子代理共享同一块
// 桌面，同时注入鼠标/键盘会互相打断（谁点的窗口在前台全凭运气）。观察类工具
// （computer_screenshot / computer_windows / computer_wait）不在此列——子代理
// 看屏幕是正当需求，截到的画面也只进它自己会话的随图队列。
func isComputerInputTool(name string) bool {
	switch name {
	case "computer_click", "computer_move", "computer_drag",
		"computer_scroll", "computer_type", "computer_keys", "computer_focus":
		return true
	default:
		return false
	}
}
