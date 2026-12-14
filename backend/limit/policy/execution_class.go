package policy

// execution_class.go —— 工具**执行副作用分类**（ExecutionClass）的单一落点。
//
// 方案事实源：docs/2026-11-20-tool-sandbox-permission/plan.md「工具分类」。
//
// 为什么判据放这里：ExecutionClass 与权限路由组是同一次判定的两个面——"这个工具
// 属于哪一簇能力"（组表）与"这一簇的调用以什么方式落到宿主"（class）。组表
// （DefaultPermissionGroupList）已经是工具名 → 簇的唯一路由，所以 class 按
// **组默认 + 少量例外**派生，不另建第二张"工具 → 分类"平行表；例外只在
// 组默认与真实副作用明确不一致的工具上写，并各自给出理由。
//
// 消费方：backend/tool/registry 的执行网关按 class 决定"要不要沙箱 provider"，
// strict 档对 unknown 一律拒绝。词表（dto.ExecutionClass*）的事实源在 contract/dto，
// 这里只做映射，不复制字面量。

import (
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// groupExecutionClasses 是路由组 → 默认 ExecutionClass 的映射（判据单点）。
//
// 一个组一个默认值，语义与组表头注一致：
//
//	ro          只读工作区文件面 → workspace_read
//	rw          写项目文件/工作台 → workspace_write
//	rw_session  本会话进程内状态（compact_context）→ pure
//	rw_desktop  共享外设 → desktop
//	ctl         循环控制流，进程内状态 → pure
//	sched       定时任务运维，进程内调度台账 → pure
//	adm         改能力面本身，进程内状态 → pure
//	bash        命令执行 → process
//
// 新增路由组时必须在这里补默认值——TestExecutionClassCoversAllGroups 钉住这条
// （缺组的后果是那些工具按 unknown 判，strict 下全部拒绝，fail closed 但不可用）。
var groupExecutionClasses = map[string]dto.ExecutionClass{
	GroupRO:          dto.ExecutionClassWorkspaceRead,
	GroupRW:          dto.ExecutionClassWorkspaceWrite,
	GroupRWSession:   dto.ExecutionClassPure,
	GroupRWDesktop:   dto.ExecutionClassDesktop,
	GroupCTL:         dto.ExecutionClassPure,
	GroupSched:       dto.ExecutionClassPure,
	GroupAgentManage: dto.ExecutionClassPure,
	GroupADM:         dto.ExecutionClassPure,
	GroupBash:        dto.ExecutionClassProcess,
}

// toolClassOverrides 是**工具级例外**：组默认与真实副作用不一致时才写。
// 每一条都必须有理由（注释），且理由要能回答"为什么不改组默认"。
var toolClassOverrides = map[string]dto.ExecutionClass{
	// web_search 归 ro（不改任何共享状态）但真实副作用是**出网请求**：strict 档
	// 下它要按 network 类对待（网络策略不是文件策略）。
	"web_search": dto.ExecutionClassNetwork,
	// mcp_create / mcp_load 归 adm（改能力面本身），但它们会**拉起 MCP 子进程**：
	// 副作用是进程创建，不是进程内状态。
	"mcp_create": dto.ExecutionClassProcess,
	"mcp_load":   dto.ExecutionClassProcess,
	// computer_* 的只读四件（screenshot/windows/scroll_targets/wait）归 ro，但
	// 它们读的是**共享桌面**不是文件面：与 rw_desktop 同一执行通道。
	"computer_screenshot":     dto.ExecutionClassDesktop,
	"computer_windows":        dto.ExecutionClassDesktop,
	"computer_scroll_targets": dto.ExecutionClassDesktop,
	"computer_wait":           dto.ExecutionClassDesktop,
	// browser_* 运行在独立的受控浏览器实例（CDP），不抢占系统桌面键鼠，归网络/外部域。
	"browser_open":      dto.ExecutionClassNetwork,
	"browser_tabs":      dto.ExecutionClassNetwork,
	"browser_snapshot":  dto.ExecutionClassNetwork,
	"browser_read_page": dto.ExecutionClassNetwork,
	"browser_navigate":  dto.ExecutionClassNetwork,
	"browser_click":     dto.ExecutionClassNetwork,
	"browser_type":      dto.ExecutionClassNetwork,
	"browser_press":     dto.ExecutionClassNetwork,
	"browser_scroll":    dto.ExecutionClassNetwork,
	"browser_wait":      dto.ExecutionClassNetwork,
	"browser_handoff":   dto.ExecutionClassNetwork,
	// 子代理管理面归 rw（管理面易被误读为"写项目"），但它只操作作业表（进程内
	// 状态 + 终止既有进程），不创建进程、不写文件。
	// 按动词拆分后的 kill/close 与观察/取回同一副作用面：只操作作业表与现场登记。
	// job 域四件同理：list/output 只读进程内作业表；kill/close 终止既有执行体、
	// 归档行，都不创建进程、不写项目文件。
	"job_list":   dto.ExecutionClassPure,
	"job_output": dto.ExecutionClassPure,
	"job_kill":   dto.ExecutionClassPure,
	"job_close":  dto.ExecutionClassPure,
	// get_time 归 ro，但它是纯进程内计算（连文件面都不碰）。
	"get_time": dto.ExecutionClassPure,
}

// ExecutionClassForTool 解析一个工具的执行副作用分类。
//
// 判定顺序：工具级例外 → 组默认（按 DefaultPermissionGroupList 的 LMRW 路由）→
// unknown。unknown 的语义是"未声明副作用的动态工具"（MCP / 插件注入的工具名），
// strict 档直接拒绝——**不是**一个可兜底的默认值，而是 fail closed 的分类结果。
func ExecutionClassForTool(toolName string) dto.ExecutionClass {
	if override, ok := toolClassOverrides[toolName]; ok {
		return override
	}
	groups := DefaultPermissionGroupList()
	if group, routed := RoutePermissionGroup(groups, toolName); routed {
		if class, ok := groupExecutionClasses[group.Name]; ok {
			return class
		}
	}
	return dto.ExecutionClassUnknown
}

// ExecutionClassOfGroup 返回路由组的默认分类（未登记组返回 unknown，不猜）。
// 供"按组声明 class"的动态面（未来插件 manifest 的组级声明）复用同一份判据。
func ExecutionClassOfGroup(groupName string) dto.ExecutionClass {
	if class, ok := groupExecutionClasses[groupName]; ok {
		return class
	}
	return dto.ExecutionClassUnknown
}
