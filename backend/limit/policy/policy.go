package policy

// Deprecated: 判定已切到 defaultpolicy（权限 v2 S2；S3a 已删除主体层 / 位运算 /
// 向量层在本包的参与面；S3b 继续删档位预置与规则表）。

// policy.go —— 路由组表（遗留判据的**词表**部分）。
//
// 权限 v2 M3（2026-11-22）之后，本包只剩两类仍被消费的事实：
//
//	路由组表  DefaultPermissionGroupList：工具名 → 组（LMRW）。仍是工具面目录
//	          （前端图标 / ToolPermissionGroups）与执行分类的读面，随前端在 S4 退场。
//	旧档位映射 ProfileForLegacyTier / ResolveProfileValue（profile_migrate.go）：
//	          旧持久化键与旧定时任务记录 → 四模式的**唯一**映射实现。
//
// 已删除（M3）：档位目录与预设表（DefaultPermissionTiers / TierPreset / tierPresets）。
//
// 已删除（S3a）：主体类与主体授权表（root/sub/emp_ro/emp_rw、emp_<角色> 主体）、
// 逐格位授权、权限向量的展开（组 → 位）、位覆盖读法、
// 组名单式 mandate（mandate.go）。判定只回答"这个工具的声明副作用是否在当前
// mandate/模式之内"——defaultpolicy.Judge + 两旋钮（见 backend/tool/registry）。
//
// 已删除（S3b）：规则表层（DefaultPermissionRules / PermissionRulesForShell /
// 按壳折叠的 bash allowlist / 危险命令 deny / 委派 ask 规则）——判定不读
// PermissionConfig.Rules，委派点 ask 由 decls.go 的 AlwaysAsk 表达。
//
// 长期口径见 docs/2026-09-15-agent-permission-routing-groups/README.md §2；
// 路由组（哪一族）= ro / rw / rw_session / rw_desktop / ctl / sched / adm / bash。

import (
	"strings"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// 路由组名（位与默认动作见 DefaultPermissionGroupList）。
//
// 字面量的**唯一事实在 contract/dto**（dto.PermissionGroup*）：组名
// 同时是"前端权限装配面板"的格子名与"写入侧校验"的枚举，两边必须是同一份；
// 这里只做别名，方便本包内部引用。
const (
	GroupRO        = dto.PermissionGroupRO        // 读簇：不改任何共享状态
	GroupRW        = dto.PermissionGroupRW        // 写簇：项目文件 + 自有工作台
	GroupRWSession = dto.PermissionGroupRWSession // 写簇：本会话可变 transcript（子代理无位）
	GroupRWDesktop = dto.PermissionGroupRWDesktop // 写簇：共享外设（一块桌面，子代理无位）
	GroupCTL       = dto.PermissionGroupCTL       // 叫停 loop 簇：结束 / 挂起 / 派生 / 装载执行结构
	GroupADM       = dto.PermissionGroupADM       // 属主簇：改变能力面本身（仅 root）
	GroupBash      = dto.PermissionGroupBash      // 命令执行：bash / bash_bg / job_*
	// GroupSched 是**定时任务运维**窄组：建 / 改 / 启停 / 删 / 立即运行定时任务。
	// 它与 ctl 分开：ctl 承载的是"谁有权编排、谁有权对外发言"的控制面，sched 只
	// 改调度台账本身（任务定义与节奏），不写项目文件、不写会话工作台。
	GroupSched       = dto.PermissionGroupSched
	GroupAgentManage = dto.PermissionGroupAgentManage
)

// 位的 resource 限定口径（rw 必须落在哪片资源上）。
const (
	ResourceProject = "project" // 会话绑定的项目根（已被 ProjectScope 收窄）
	ResourceSession = "session" // 本会话的可变工作台
	ResourceDesktop = "desktop" // 共享外设：所有并行子代理共用一块桌面
)

// 位值（r=4 / w=2 / x=1）。字面量同样取自 dto（跨层词表），这里只是别名。
const (
	BitRead    uint8 = dto.PermissionBitRead
	BitWrite   uint8 = dto.PermissionBitWrite
	BitExecute uint8 = dto.PermissionBitExecute
	BitAll     uint8 = dto.PermissionBitAll
)

// DefaultPermissionGroupList 是默认路由组表：按工具名 glob 路由，组带对象 mode 与默认动作。
//
// 路由是 LMRW（最后匹配胜出，与框架 routeLocked 同语义），因此工具名只落入最终
// 命中的组；语义判据见设计稿 §2.2：ro 不碰共享状态、rw 写项目/工作台、bash 执行
// 命令、ctl 改循环控制流、adm 改能力面本身。adm 是内部组，不进入公开权限标签。
func DefaultPermissionGroupList() []toolspermission.PermissionGroup {
	return []toolspermission.PermissionGroup{
		{
			Name:    GroupRO,
			Mode:    BitRead,
			Default: toolspermission.ActionAllow,
			Match: []string{
				"read_file", "read_plan", "read_tool_result", "read_compressed_turn",
				"search_history", "grep_search", "glob",
				// read_batch 派发的是一批**只读**扇出作业（Kind=inline），不碰共享状态：
				// 派发面免打断，取回/终止/销项走 job_*（bash 簇）。
				"read_batch",
				"get_time", "web_search",
				"todo_status", "todolist_status", "goal_status",
				"plugins_list", "skills_list", "mcp_list",
				// show_files（2026-10-12，J-2）：agent 请求 GUI 打开待审阅文件。归 ro
				// 而非 rw_desktop/session——它不改任何共享状态：请求落在**本会话**的
				// 只读快照段里（人可忽略、可关掉，不是模态框/置顶窗），且工具返回值
				// 只带路径与计数（文件内容不进上下文，也不写任何文件）。定级结论：
				// 「agent 控制 agentGUI / 只读浏览」档，不高于会话读写档（见
				// docs/arch/agent-permission-subjects.md §2.2 与 §7.2 第 5 条）。
				"show_files",
				// project_board_read（M4）：按需读**派生投影**（会话任务行 / 里程碑）。
				// 归 ro：它只读、有界，不改任何共享状态，也不写任何文件；工具本身是否
				// 存在由装配门决定（limits.project_board.enabled）。
				"project_board_read",
				// memory_read / memory_search（2026-10-30）：长期记忆的只读面。
				// 归 ro：只读本会话项目根 / agent 数据根下的记忆账本，不改共享状态、
				// 不写任何文件；写入面（memory_write / memory_delete）在 rw 簇。
				"memory_read", "memory_search",
				// scheduled_task_board（2026-11-22）：**全局**定时任务看板（只读）。
				// 归 ro：任务定义本来就是全局单一份（<数据根>/.seelex/scheduled-tasks.jsonl，
				// 不按会话/项目分区），所有主体都有读位、免审批——"所有 agent 都能看
				// 全局看板"就是这一条。它只读快照与运行记录，不改共享状态、不写文件；
				// 写入面 scheduled_task_manage 在 sched 窄组（只改调度台账，与 ctl 分开）。
				"scheduled_task_board",
				// media_parse（2026-11-21，v26 Dot-IM）：把媒体 ref 读回成模型可读
				// 文本（text/*、json；图片只回元数据）。归 ro：只读会话媒体分区、
				// 有界截断，不写任何文件、不改任何共享状态（vision 解析走既有
				// Attachments 通道，本工具不重复读图）。
				"media_parse",
				// Dot 管家的只读检索面（v30 M2 批次一/二 + M2 尾巴 + M3）：跨会话主观
				// 摘要定位 / 分片 grep / 只读总结 / 公共职责名录 / 自身任务 KV 看板。
				// 归 ro：全部只读（读 store/dot 索引与共享分片、读注册表），不写任何
				// 聚合；名录与看板刻意不含他人私有面（§0.6"知己直读、知人必问"）。
				"dot_session_digest_lookup",
				"dot_chat_grep",
				"dot_chat_inspect",
				"dot_roster",
				"dot_task_board",
				// skill_activate（2026-10-31 改档）：把当前插件的**一个技能**注入本会话的
				// skill 层，等价于"按目录翻开一页说明"——读的是技能目录，改的只有本会话
				// 的 ActiveSkills，不碰项目文件、不扩工具面、不改任何跨会话共享状态。
				// 原先与 switch_plugin / plugins_reload 同放在 adm（默认 ask）是过度定级：
				// 模型每命中一次技能就要人点一次确认，把"读一页文档"变成了提权动作。
				// 能力面收窄由 policy.go 的子代理可见性（sceneScopeExcludedTool）与员工的
				// 插件装配各自负责，不再靠"每次问人"兜。
				"skill_activate",
				"subagents_list", "subagents_output",
				"computer_screenshot", "computer_windows", "computer_scroll_targets", "computer_wait",
			},
		},
		{
			Name:     GroupRW,
			Mode:     BitRead | BitWrite,
			Resource: ResourceProject,
			Default:  toolspermission.ActionAllow,
			Match: []string{
				"write_file", "edit_file",
				// 子代理管理动词是会话作业面的管理工具（observe/fetch/kill/done），
				// 也管理 teammate 等非 shell 作业，因此留在项目写簇；bash_bg 与 job_*
				// 只管理本会话 shell 执行体，归独立的 bash 簇。
				"subagents_kill", "subagents_close",
				"todo_init", "todo_add", "todo_done",
				"todolist_init", "todolist_add", "todolist_done",
				"task_add", "taskadd",
				"project_refresh", "plugin_create", "skill_create",
				// memory_write / memory_delete（2026-10-30）：长期记忆的写入面。
				// 归 rw 项目簇：它们往 `<项目根>/.seelex/memory/` 或 agent 数据根
				// `<数据根>/memory/` 追加账本行——写的是持久事实，不是会话工作台
				// （后者是 rw_session），也不是外设（rw_desktop）。
				"memory_write", "memory_delete",
			},
		},
		{
			Name:     GroupRWSession,
			Mode:     BitRead | BitWrite,
			Resource: ResourceSession,
			Default:  toolspermission.ActionAllow,
			Match:    []string{"compact_context"},
		},
		{
			Name:     GroupRWDesktop,
			Mode:     BitRead | BitWrite,
			Resource: ResourceDesktop,
			Default:  toolspermission.ActionAsk,
			Match: []string{
				"computer_click", "computer_move", "computer_drag", "computer_scroll",
				"computer_type", "computer_keys", "computer_focus",
			},
		},
		{
			Name:    GroupCTL,
			Mode:    BitExecute,
			Default: toolspermission.ActionAllow,
			Match: []string{
				"task_complete", "task_failed", "task_needs_user_decision", "task_check_node",
				"ask_approve",
				// goal 栈是主代理的治理状态：policy.go 对子代理整族不可见，
				// 因此跟着 ctl 一起断位（比设计稿 §3.2 的 rw 更贴合现有口径）。
				"goal_begin", "goal_update", "goal_done",
				// M3/M8 统一 Goal 计划面与 Subagent 执行面（旧 team_* alias 已彻底删除）。
				"goal_plan", "goal_work", "goal_item", "goal_milestone", "goal_join", "goal_close",
				"subagent_dispatch", "subagent_message", "subagent_context", "subagent_items",
				"subagent_accept", "subagent_fail", "subagent_recover",
				"subagents_dispatch", "subagents_send", "subagents_settle",
				// 新作业契约：下级会话派发与追问（与 subagents_dispatch 同属委派面）。
				"session_spawn", "job_send",
				// im_send（2026-11-21，v26 Dot-IM）：Dot master 的 IM 发送面。归 ctl
				// 而非 rw：它不写项目与会话的任何持久事实（正文经 dot.send 事件过
				// 板落盘，工具本身零写），是"会话对外发一条消息"的循环控制面——
				// 与 team_message（员工对话发送）同族；master 主体（root）默认
				// allow，员工/子代理断位（不该替 Dot 发消息）。
				"im_send",
				// dot_summon（v30 M2 二批，S08）：Dot 传唤另一 Dot——经 hub 建/复用
				// a2a 会话并投递开场白，是"对外发起新会话"的控制面（与 im_send
				// 同族：master 默认 allow，员工/子代理断位）。
				// dot_dispatch_workers / dot_cancel_dispatch / dot_resume_worker
				// （v30 M3，裁决 11/13/14）：任务派发/级联刹停/人类锚点提权续跑——
				// 同一控制面族（板侧另有 S14 管辖权与锚点实证校验）。
				"dot_summon",
				"dot_chat_create",
				"dot_chat_invite",
				"dot_chat_leave",
				"dot_dispatch_workers",
				"dot_cancel_dispatch",
				"dot_resume_worker",
			},
		},
		{
			// sched（定时任务运维，2026-11-22）：建 / 改 / 启停 / 删 / 立即运行的
			// 写入口 scheduled_task_manage。**与 ctl 分开成独立窄组**：worker agent
			// 就是 seelex agent 的 session，master 与 worker 都要能管理自动化任务
			// （用户裁决），但 ctl 还承载 subagents_dispatch / team_* / im_send 这些控制
			// 面——放宽 ctl 会连带把"谁有权编排、谁有权对外发言"开放给子代理，是
			// 控制面越权。因此这里只开"改调度台账"这一件事：不写项目文件、不写
			// 会话工作台，组位 x（能执行这一类运维动作）。
			//
			// 位置在 ctl 之后、adm 之前：路由是 LMRW（最后匹配胜出），窄组必须排在
			// 宽组之后才不会被 ctl 抢走匹配（同时 scheduled_task_manage 已从 ctl 的
			// Match 删除，归属只有这一处）。
			Name:    GroupSched,
			Mode:    BitExecute,
			Default: toolspermission.ActionAllow,
			Match:   []string{"scheduled_task_manage"},
		},
		{
			Name:    GroupAgentManage,
			Mode:    BitExecute,
			Default: toolspermission.ActionAllow,
			Match:   []string{"agent_list", "agent_get", "agent_create", "agent_update", "agent_delete"},
		},
		{
			Name:    GroupADM,
			Mode:    BitAll,
			Default: toolspermission.ActionAsk,
			Match: []string{
				// skill_activate 已改档到 ro（见上）：它只读技能目录、只改本会话的
				// ActiveSkills，不扩工具面，不该按"每次问人"的属主级动作处理。
				"switch_plugin", "switch_mode",
				"plugins_reload", "mcp_create", "mcp_load",
			},
		},
		{
			Name:    GroupBash,
			Mode:    BitExecute,
			Default: toolspermission.ActionAllow,
			// job 域四件（§7）：管的都是后台执行体。
			Match: []string{"bash", "bash_bg", "job_list", "job_output", "job_kill", "job_close"},
		},
	}
}

// 默认主体授权表随主体层在权限 v2 S3a 删除：主体 → 组 → 位的授权
// 账本不再存在。判定只读工具声明 + 两旋钮（defaultpolicy.Judge），路由组表仍作为
// 可见性/目录读面保留到 S3b（前端退场）。

// 默认规则表层随权限 v2 S3b 删除：写类工具 ask / bash allowlist / 危险命令 deny
// 不再作为第二份判据存在。委派点 ask 由 decls.go 的 AlwaysAsk 表达，其余判定
// 由上游 defaultpolicy.Judge 的两旋钮完成。

// RoutePermissionGroup 按名字 glob 路由到路由组（LMRW：最后匹配胜出）。
// 与框架 checker.routeLocked 同语义，供 Enforcer 在判定前回答"这个工具分封过吗"。
func RoutePermissionGroup(groups []toolspermission.PermissionGroup, toolName string) (toolspermission.PermissionGroup, bool) {
	var matched toolspermission.PermissionGroup
	found := false
	for _, group := range groups {
		for _, pattern := range group.Match {
			if matchToolGlob(pattern, toolName) {
				matched, found = group, true
				break
			}
		}
	}
	return matched, found
}

// matchToolGlob 与框架 permission.matchGlob 同语义：只有 `*` 通配，整串匹配。
func matchToolGlob(pattern, name string) bool {
	if pattern == "" || name == "" {
		return pattern == name
	}
	if pattern == "*" {
		return true
	}
	if !strings.Contains(pattern, "*") {
		return pattern == name
	}
	pi, ni := 0, 0
	star, mark := -1, 0
	for ni < len(name) {
		switch {
		case pi < len(pattern) && pattern[pi] == name[ni]:
			pi++
			ni++
		case pi < len(pattern) && pattern[pi] == '*':
			star, mark = pi, ni
			pi++
		case star != -1:
			pi = star + 1
			mark++
			ni = mark
		default:
			return false
		}
	}
	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}
	return pi == len(pattern)
}
