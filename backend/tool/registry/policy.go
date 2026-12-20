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
//
// 第三类例外是**能力面切换工具**（2026-12-19 用户裁决：子代理不能切 plugin，自己或
// main 都不行；main agent 可自切、可切回）：switch_plugin / switch_mode 只对主代理面
// 可见，判据是 delegatedExecutionPlane(ctx) × capabilitySwitchTool(name)（见 Filter）。
// skill_activate 不在隐藏集内（2026-12-20 用户裁决）：委派面也能调用它激活本角色装配
// 插件集合内的技能，范围由 skill_activate handler 的角色插件装配列表约束，不靠隐藏。
type Policy struct {
	deps PolicyDeps
}

// NewPolicy 构造可见性策略。
func NewPolicy(deps PolicyDeps) *Policy {
	return &Policy{deps: deps}
}

// Filter 按执行面与插件配置过滤可见工具集。
//
// 能力面权限（2026-12-19 用户裁决，I3）是循环里的第一条规则：
//
//	if delegatedExecutionPlane(ctx) && capabilitySwitchTool(name): 丢弃
//
// 为什么不靠插件 include 兜：被委派面有两支——进程内子代理（SceneScope）与跨进程
// 子会话（角色回合 / teammate 回合，ctx 里只有 WithDelegatedExecution 的派工单，没有
// SceneScope）。sceneScopeExcludedTool 那条只认前一支；后一支的工具面由装配集合的
// include 决定，而 `default` 这类插件不写 include（= 不收窄），于是 `general-purpose`
// （plugins=[default]）、`mbd-studio` 系角色的子会话仍看得到 switch_plugin，父无上限时
// 调用成功并翻了**进程全局**激活。所以"这次调用是不是被委派面"只读
// delegatedExecutionPlane 这一份判据（它同时覆盖两支），不按角色名、不按插件集合猜。
//
// 隐藏发生在可见性策略这一处：模型拿到的工具面与派发侧的复核
// （agent/bridge.RegistryRuntime：VisibleTools 与 Dispatch 读同一个已装配策略，隐藏
// 工具返回 ErrToolNotVisible）算的是同一个函数——模型看不到的名字即使猜出来去调
// 也会被拒，不存在"面里没有、调得通"的缝。
func (p *Policy) Filter(ctx context.Context, tools []types.Tool) []types.Tool {
	if p == nil {
		return tools
	}
	// 执行面的事实只解析一次：下面每条规则问的都是同一个 ctx。
	delegated := delegatedExecutionPlane(ctx)
	scope := dto.SceneScopeFromContextOrEmpty(ctx)
	filtered := make([]types.Tool, 0, len(tools))
	for _, tool := range tools {
		name := tool.Function.Name
		// 能力面权限（I3）：被委派执行面看不到改变能力面本身的工具。每条规则都只做
		// 丢弃，先后不改变结果；放在最前只是让它先于"按作用域 / 按插件"的收窄被读到。
		if delegated && capabilitySwitchTool(name) {
			continue
		}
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
	case "goal_begin", "goal_update", "goal_status", "goal_done":
		return true
	default:
		return false
	}
}

// capabilitySwitchTool 判断「改变能力面本身」的工具：switch_plugin / switch_mode。
// 它是这个判据的**唯一实现**——被委派面的隐藏（Filter 的第一条规则）与进程内子代理
// 的排除集（sceneScopeExcludedTool）读的都是这一份，不各写一遍名单。
//
// 2026-12-19 用户裁决：子代理（被委派执行面）不能切 plugin，自己或 main 都不行；
// main agent（主代理面）可自切、可切回。动因是成本与模型注意力——切插件会改写
// system prompt 与工具面，稳定前缀一变，上下文缓存整段失效。
//
// 2026-12-20 用户裁决：skill_activate 不属于能力面切换工具——委派面可见且可调用，
// 但只能激活角色装配插件集合内的技能（范围判据在 skill.Registry/角色装配，不在本文件）。
func capabilitySwitchTool(name string) bool {
	switch name {
	case "switch_plugin", "switch_mode":
		return true
	default:
		return false
	}
}

// sceneScopeExcludedTool 判断**进程内子代理**不可见的全局状态工具：这些工具操作
// runtime/会话级单例状态，并行子代理调用会造成语义冲突。其余工具与主代理
// 一致可见。
//
// 排除集由两段组成，两段的生效面不同：
//   - 能力面切换工具（capabilitySwitchTool）：对**所有**被委派面隐藏——Filter 按
//     delegatedExecutionPlane 判，进程内子代理也落在那一支上；
//   - 会话级单例状态工具（task 终态 / agent 族 / compact_context）：只对进程内
//     子代理隐藏（既有行为，本次不变）。
//
// 这里仍然**包含**前一段：本函数回答的是"进程内子代理的排除集"这个事实，不是
// Filter 的执行顺序——规则怎么排、由谁先判，都不该改变这份集合。
//
// 2026-09-08 增补（历史成因，仍然成立）：switch_plugin/switch_mode 在子代理
// ChatStream 持会话锁期间执行时，handler 会同步调 SetSystemPrompt 重入同一会话锁 →
// 自锁死锁（headless 真实 API 复现：一个子代理 done、另一个 running 卡死，行
// Assignee 停留在 main）。skill_activate 不在此列：它只压会话 skill 层并通知，不调
// SetSystemPrompt，2026-12-20 起对委派面开放（按角色插件装配范围解析）。
func sceneScopeExcludedTool(name string) bool {
	if capabilitySwitchTool(name) {
		return true
	}
	switch name {
	case "task_complete", "task_failed", "task_needs_user_decision",
		"agent_list", "agent_get", "agent_create", "agent_update", "agent_delete",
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
