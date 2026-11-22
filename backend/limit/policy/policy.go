package policy

// Deprecated: 判定已切到 defaultpolicy（权限 v2 S2；S3a 已删除主体层 / 位运算 /
// 向量层在本包的参与面；S3b 继续删档位预置与规则表）。

// policy.go —— 路由组表与规则表（遗留判据的**词表**部分）。
//
// 权限 v2 S3a（2026-11-22）之后，本包只剩三类仍被消费的事实：
//
//	路由组表  DefaultPermissionGroupList：工具名 → 组（LMRW）。仍是工具面目录
//	          （前端图标 / ToolPermissionGroups）与执行分类的读面，S3b 再退场。
//	规则表    PermissionRulesForShell：框架 checker 的 rule 层（判定 v2 不读它）。
//	档位读面  PermissionTierFor → MigrateLegacyTier：旧持久化键 → 四模式的映射。
//
// 已删除（S3a）：主体类与主体授权表（root/sub/emp_ro/emp_rw、emp_<角色> 主体）、
// 逐格位授权、权限向量的展开（组 → 位）、位覆盖读法（GrantCoversGroup）、
// 组名单式 mandate（mandate.go）。判定只回答"这个工具的声明副作用是否在当前
// mandate/模式之内"——defaultpolicy.Judge + 两旋钮（见 backend/tool/registry）。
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
	GroupBash      = dto.PermissionGroupBash      // 命令执行：bash / bash_bg / bg_manage
	// GroupSched 是**定时任务运维**窄组：建 / 改 / 启停 / 删 / 立即运行定时任务。
	// 它与 ctl 分开：ctl 承载的是"谁有权编排、谁有权对外发言"的控制面，sched 只
	// 改调度台账本身（任务定义与节奏），不写项目文件、不写会话工作台。
	GroupSched = dto.PermissionGroupSched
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
				// 派发面免打断，取回/终止/销项走 bg_manage（bash 簇）。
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
				// skill_activate（2026-10-31 改档）：把当前插件的**一个技能**注入本会话的
				// skill 层，等价于"按目录翻开一页说明"——读的是技能目录，改的只有本会话
				// 的 ActiveSkills，不碰项目文件、不扩工具面、不改任何跨会话共享状态。
				// 原先与 switch_plugin / plugins_reload 同放在 adm（默认 ask）是过度定级：
				// 模型每命中一次技能就要人点一次确认，把"读一页文档"变成了提权动作。
				// 能力面收窄由 policy.go 的子代理可见性（sceneScopeExcludedTool）与员工的
				// 插件装配各自负责，不再靠"每次问人"兜。
				"skill_activate",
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
				// jobs_manage 是 Seele jobs 的**通用管理工具**（observe/fetch/kill/done），
				// 也管理 teammate 等非 shell 作业，因此留在项目写簇；bash_bg / bg_manage
				// 只管理本会话 shell 执行体，归独立的 bash 簇。
				"jobs_manage",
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
				"ask_approve", "fork_subagents",
				// goal 栈是主代理的治理状态：policy.go 对子代理整族不可见，
				// 因此跟着 ctl 一起断位（比设计稿 §3.2 的 rw 更贴合现有口径）。
				"goal_begin", "goal_update", "goal_done",
				// teamwork leader 编排面：改的是"团队顺序与作业"这条循环控制流，
				// 与 fork_subagents 同族——sub/员工断位（teammate 不该编排
				// 团队），主代理（root）默认 allow。
				"team_plan", "team_dispatch", "team_join", "team_milestone", "team_close", "team_context",
				"team_message",
				// Work Item 口径（2026-10-03）：排活 / 调整 / 验收 / 判失败 / 中断恢复。
				// 与上面同族——它们改的都是"团队顺序与结论"，员工与子代理一律断位。
				"team_work", "team_item", "team_accept", "team_fail", "team_recover", "team_items",
				// im_send（2026-11-21，v26 Dot-IM）：Dot master 的 IM 发送面。归 ctl
				// 而非 rw：它不写项目与会话的任何持久事实（正文经 dot.send 事件过
				// 板落盘，工具本身零写），是"会话对外发一条消息"的循环控制面——
				// 与 team_message（员工对话发送）同族；master 主体（root）默认
				// allow，员工/子代理断位（不该替 Dot 发消息）。
				"im_send",
			},
		},
		{
			// sched（定时任务运维，2026-11-22）：建 / 改 / 启停 / 删 / 立即运行的
			// 写入口 scheduled_task_manage。**与 ctl 分开成独立窄组**：worker agent
			// 就是 seelex agent 的 session，master 与 worker 都要能管理自动化任务
			// （用户裁决），但 ctl 还承载 fork_subagents / team_* / im_send 这些控制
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
			Match:   []string{"bash", "bash_bg", "bg_manage"},
		},
	}
}

// DefaultPermissionSubjects 随主体层在权限 v2 S3a 删除：主体 → 组 → 位的授权
// 账本不再存在。判定只读工具声明 + 两旋钮（defaultpolicy.Judge），路由组表仍作为
// 可见性/目录读面保留到 S3b（前端退场）。

// DefaultPermissionRules 是默认的最细粒度覆盖层（args 级）：把"必须问人"和
// "必须拒绝"的工具钉死，其余交给路由组的默认动作。
//
// 顺序即语义：框架按 LMRW（最后匹配胜出）求值，所以 danger deny 放最后。
// 命令行工具（bash）的 patterns 匹配的是**命令本身**（见 policyArgsFor）。
//
// 方言：本函数给的是 **POSIX 方言**那一份（历史默认；等价于
// `PermissionRulesForShell(ShellBash)`）。组合根按装配期解析出的**实际壳**选方言——
// 见 PermissionRulesForShell 与 shell_fact.go。
func DefaultPermissionRules() []toolspermission.PermissionRule {
	return PermissionRulesForShell(ShellBash)
}

// bashAllowPatterns 是"免打断的读命令"这一层的**唯一一份**表，按方言分槽。
//
// 为什么要按壳分派：这一层的模式匹配的是**命令文本**，它放行就意味着"这条命令不会
// 需要人看着"。而同一个字符串在不同壳里是两回事——`ls -la` 在 Git Bash 下是列目录，
// 在 PowerShell 下是**必然失败**（`-la` 不是 Get-ChildItem 的参数）。此前这张表写死
// POSIX 形态，而本机 shell 可能已经是 PowerShell，于是命令"**过闸即死**"：白名单放行、
// 执行失败、模型只拿到一条执行错误（审计 D4 实测 34.4% 的调用折在判定上）。
//
// 共享槽与方言槽分开：`git *` / `go test *` 这类两种壳下都成立的命令只写一份，
// 方言差异只出现在"读写文件/搜索/环境"那几条上。
var bashAllowPatterns = struct {
	Shared     []string
	POSIX      []string
	PowerShell []string
	Cmd        []string
}{
	Shared: []string{"git *", "echo *", "go test *", "go build *", "go vet *", "gofmt *"},
	POSIX: []string{"ls *", "cat *", "head *", "tail *",
		"pwd", "which *", "whoami", "date", "df *", "du *", "printenv"},
	PowerShell: []string{"Get-ChildItem*", "Get-Content *", "Get-Location", "Get-Date",
		"Get-Command *", "Get-Item *", "Select-String *", "Select-Object *", "Where-Object *",
		"Test-Path *", "Measure-Object *"},
	Cmd: []string{"dir *", "dir", "type *", "where *", "findstr *", "cd"},
}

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
