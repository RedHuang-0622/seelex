package policy

// Deprecated: 判定已切到 defaultpolicy（权限 v2 S2；S3 删除本层的判定参与面）。

// policy.go —— 权限**判据**（主体 × 路由组 × 位 × 动作）的单一落点。
//
// 2026-10-16 从 seelebridge/tools/permission_policy.go 的前半段归位（M2-C4，行为零变化）：
// 这里只留**纯判据与词表**；带状态的执行门（PermissionGate 及其 classFor /
// decideFor / enforce* / visibleFor / ToolFaceFor*）与注册表仍留在 backend/tool/registry。
//
// 长期口径见 docs/2026-09-15-agent-permission-routing-groups/README.md §2；下面是
// 它在 seelex 侧的可执行形态：
//
//	主体（谁在调用）   root（主代理 / entry 节点 / goalplan 节点，uid 0）
//	                   sub（子代理：plan kind:agent 节点 / fork_subagents 派生）
//	                   emp_ro / emp_rw（员工：由 dto.RoleSpec.ToolsPolicy 决定）
//	路由组（哪一族）   ro / rw / rw_session / rw_desktop / ctl / sched / adm / bash（按名字 glob 路由）
//	位（rwx）          组给 mode，主体给 grant；位齐 → 组默认动作，位缺 → 不可路由
//	动作              组默认 allow/ask；rules 做最细粒度覆盖（LMRW 最后匹配胜出）
//
// 三条产品决定（不是可选配置）：
//
//  1. **子代理没有人类在环**：任何"需要问人"的调用（组默认 ask / 规则 ask / 位缺）
//     一律**直接拒绝**，绝不落到执行选择页面上去挂起等待。子代理的授权范围由位
//     表达（位齐 = 授权范围内），作用域另有 worktree / ProjectScope 收窄。
//  2. **员工有宿主人类，且赋权即免审批**：位齐（在 leader 下发的权限范围内）→
//     **直接执行**，不再落回 rules 的"问人"；位缺 / 未分封（权外）→ 走执行选择
//     页面**提权**（人类的选择页 = sudo 口令，单次放行）。显式 deny 规则仍然硬，
//     不因提权页面而变成可放开。
//  3. **主代理完全落回框架**：组默认 + rules 的判定与接线前逐条一致，权责模型
//     对 root 只增加"位必须齐"这一道（root 全位，等价于不增加）。
//
// 主体与框架 `permission.Engine` 是同一个 id：middleware 把主体写进 ctx
// （WithEngine），checker 用它查授权表，backend/tool/registry 的 Enforcer 用同一身份做类策略。

import (
	"strings"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// permission_policy.go — 权责模型（主体 × 路由组 × 位 × 动作）的单一落点。
//
// 长期口径见 docs/2026-09-15-agent-permission-routing-groups/README.md §2；本文件是
// 它在 seelex 侧的可执行形态：
//
//	主体（谁在调用）   root（主代理 / entry 节点 / goalplan 节点，uid 0）
//	                   sub（子代理：plan kind:agent 节点 / fork_subagents 派生）
//	                   emp_ro / emp_rw（员工：由 dto.RoleSpec.ToolsPolicy 决定）
//	路由组（哪一族）   ro / rw / rw_session / rw_desktop / ctl / sched / adm / bash（按名字 glob 路由）
//	位（rwx）          组给 mode，主体给 grant；位齐 → 组默认动作，位缺 → 不可路由
//	动作              组默认 allow/ask；rules 做最细粒度覆盖（LMRW 最后匹配胜出）
//
// 三条产品决定（不是可选配置）：
//
//  1. **子代理没有人类在环**：任何"需要问人"的调用（组默认 ask / 规则 ask / 位缺）
//     一律**直接拒绝**，绝不落到执行选择页面上去挂起等待。子代理的授权范围由位
//     表达（位齐 = 授权范围内），作用域另有 worktree / ProjectScope 收窄。
//  2. **员工有宿主人类，且赋权即免审批**：位齐（在 leader 下发的权限范围内）→
//     **直接执行**，不再落回 rules 的"问人"；位缺 / 未分封（权外）→ 走执行选择
//     页面**提权**（人类的选择页 = sudo 口令，单次放行）。显式 deny 规则仍然硬，
//     不因提权页面而变成可放开。
//  3. **主代理完全落回框架**：组默认 + rules 的判定与接线前逐条一致，权责模型
//     对 root 只增加"位必须齐"这一道（root 全位，等价于不增加）。
//
// 主体与框架 `permission.Engine` 是同一个 id：middleware 把主体写进 ctx
// （WithEngine），checker 用它查授权表，本文件的 Enforcer 用同一身份做类策略。

// SubjectClass 是"谁在调用"的分类口径（Linux user 维度）。
type SubjectClass string

const (
	// SubjectClassRoot 是主代理 / Plan entry 节点 / goalplan 节点：持全部位（uid 0 / sudo）。
	SubjectClassRoot SubjectClass = SubjectClass(toolspermission.SubjectRoot)
	// SubjectClassSub 是子代理：ro + rw(project)，ctl=0、adm=0、rw 不含 desktop/session。
	SubjectClassSub SubjectClass = "sub"
	// SubjectClassEmployeeRO 是 ToolsPolicy=readonly 的员工：只有读位。
	SubjectClassEmployeeRO SubjectClass = "emp_ro"
	// SubjectClassEmployeeRW 是 ToolsPolicy=readwrite 的员工：读位 + 项目写位。
	SubjectClassEmployeeRW SubjectClass = "emp_rw"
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

// DefaultPermissionSubjects 是默认授权表：主体 → 各组位与 resource 限定。
//
// root 全位（含 desktop / session）；sub 拿满项目写位但 ctl/adm 断位、无共享外设位；
// 员工按 ToolsPolicy 两档（只读 / 读+项目写），ctl/adm 与共享外设同样断位。
// sched（定时任务运维）是窄组：root / sub / emp_rw 有 x 位，emp_ro 保持 0 位。
func DefaultPermissionSubjects() map[toolspermission.Subject]toolspermission.SubjectGrant {
	root := toolspermission.SubjectGrant{Bits: map[string]toolspermission.GrantBit{
		GroupRO:        {Bits: BitRead},
		GroupRW:        {Bits: BitRead | BitWrite, Resources: []string{ResourceProject}},
		GroupRWSession: {Bits: BitRead | BitWrite, Resources: []string{ResourceSession}},
		GroupRWDesktop: {Bits: BitRead | BitWrite, Resources: []string{ResourceDesktop}},
		GroupCTL:       {Bits: BitExecute},
		GroupADM:       {Bits: BitAll},
		GroupBash:      {Bits: BitExecute},
		// 定时任务运维：master（root）能建 / 改 / 启停 / 删 / 立即运行。
		GroupSched: {Bits: BitExecute},
	}}
	sub := toolspermission.SubjectGrant{Bits: map[string]toolspermission.GrantBit{
		GroupRO:   {Bits: BitRead},
		GroupRW:   {Bits: BitRead | BitWrite, Resources: []string{ResourceProject}},
		GroupCTL:  {Bits: 0},
		GroupADM:  {Bits: 0},
		GroupBash: {Bits: BitExecute},
		// worker（子代理）同样要能管理自动化任务：给 sched 的 x 位，但 ctl 仍断位
		// ——只开"调度台账运维"这一件事，不开编排/对外发言的控制面。
		GroupSched: {Bits: BitExecute},
	}}
	employeeRO := toolspermission.SubjectGrant{Bits: map[string]toolspermission.GrantBit{
		GroupRO:  {Bits: BitRead},
		GroupRW:  {Bits: 0},
		GroupCTL: {Bits: 0},
		GroupADM: {Bits: 0},
		// 只读员工保持只读：定时任务写入口断位（这是本批的取舍）。
		GroupSched: {Bits: 0},
	}}
	employeeRW := toolspermission.SubjectGrant{Bits: map[string]toolspermission.GrantBit{
		GroupRO:   {Bits: BitRead},
		GroupRW:   {Bits: BitRead | BitWrite, Resources: []string{ResourceProject}},
		GroupCTL:  {Bits: 0},
		GroupADM:  {Bits: 0},
		GroupBash: {Bits: BitExecute},
		// 可写员工与 worker 同口径：能管理定时任务。
		GroupSched: {Bits: BitExecute},
	}}
	return map[toolspermission.Subject]toolspermission.SubjectGrant{
		SubjectForClass(SubjectClassRoot):       root,
		SubjectForClass(SubjectClassSub):        sub,
		SubjectForClass(SubjectClassEmployeeRO): employeeRO,
		SubjectForClass(SubjectClassEmployeeRW): employeeRW,
	}
}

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

// SubjectForClass 把主体类映射成框架授权主体 id（= 写入 ctx 的 engine id）。
func SubjectForClass(class SubjectClass) toolspermission.Subject {
	switch class {
	case SubjectClassSub:
		return toolspermission.Subject(SubjectClassSub)
	case SubjectClassEmployeeRO:
		return toolspermission.Subject(SubjectClassEmployeeRO)
	case SubjectClassEmployeeRW:
		return toolspermission.Subject(SubjectClassEmployeeRW)
	default:
		return toolspermission.Subject(toolspermission.SubjectRoot)
	}
}

// GrantCoversGroup 随位运算层在权限 v2 S3a 删除：它的调用方（Enforce 的
// worker 裁决与 ToolFaceForSubject）同批删除；判定 v2 不再读"主体授权条目的位
// 是否覆盖组 Mode"。

// ClassForToolsPolicy 把员工的 ToolsPolicy 口径映射成主体类：
// readonly → emp_ro；readwrite → emp_rw；full / inherit(空) / 未识别 → root（继承宿主默认）。
func ClassForToolsPolicy(policy string) SubjectClass {
	switch strings.ToLower(strings.TrimSpace(policy)) {
	case "readonly":
		return SubjectClassEmployeeRO
	case "readwrite":
		return SubjectClassEmployeeRW
	default:
		return SubjectClassRoot
	}
}

// ClassForSceneScope 把工具调度 ctx 的节点作用域映射成主体类：带 NodeID 的
// RoleSubAgent 节点 = 子代理；其余（无作用域 / 主代理 / entry / goalplan）= root。
// 口径与 tools/policy.go 的可见性判定同源（它同样只按 RoleSubAgent 收窄）。
func ClassForSceneScope(scope dto.SceneScope) SubjectClass {
	if scope.SceneID != "" && scope.Role == dto.RoleSubAgent {
		return SubjectClassSub
	}
	return SubjectClassRoot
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
