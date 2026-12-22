package policy

// decls.go —— 工具**权限声明**（defaultpolicy.Decl）的单一落点（权限 v2 S1）。
//
// 方案事实源：docs/arch/permission-model-v2.md §1.4（声明：注册期填什么）与
// docs/arch/permission-v2-program.md §2.3（S1 工具自带声明）。
//
// 声明只写**事实**，不写判定结论：
//
//	Effect    这一族操作需要哪种沙箱能力（FSRead / FSWrite / Proc / Net / Desktop）
//	Risk      后果多严重（Routine / Dangerous / Irreversible）
//	AlwaysAsk 结构性"必须问一次"（对外发送 / 发布 / 资金 / 删除用户数据）
//	PathArgs  入参里哪几个字段是路径（调用期据此抽出实际目标）
//
// 为什么是"按包聚合的一张表"而不是 78 个注册点各写一遍：
//   - 注册点只负责注册，不负责权限事实；同一包的同族工具共用一行，改一处两处都变；
//   - 未声明的工具在装配完成时**启动失败**（见 backend/tool/registry 的
//     ValidateToolDeclarations），所以"忘了声明"不会静默降级；
//   - 本表是**静态工具面**的唯一事实；运行时注册的动态工具（MCP 等）由注册
//     适配器登记保守声明（DynamicToolDecl），同样只有一份判据。
//
// 本文件只放纯数据与查表函数，不持有运行期状态（动态叠加层在 backend/tool/registry）。

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/RedHuang-0622/Seele/tools/permission/defaultpolicy"
)

// ToolDeclRow 是"一包一族共用一份声明"的一行。
//
// Tools 必须是**显式工具名**（不写 glob）：新增工具要么落进既有一行，要么
// 被启动期校验点名——通配符会让"忘了声明的工具"继承同族声明而静默通过。
type ToolDeclRow struct {
	// Package 是注册点所在包（供 review 与交付清单按包分组，不参与判定）。
	Package string
	// Tools 是共用这一份声明的工具名（稳定顺序）。
	Tools []string
	// Decl 是这一族的事实声明。
	Decl defaultpolicy.Decl
}

// toolDeclRows 是静态工具面的声明表（唯一一份）。
//
// 分组口径：一个注册包/一族同副作用工具一行；Effect / Risk 按工具真实副作用取，
// 只读=Routine、项目读写=Routine、执行命令=Dangerous、不可逆或对外=Irreversible。
// AlwaysAsk 只给"对外发送/发布/资金/删除用户数据"。
var toolDeclRows = []ToolDeclRow{
	// ── backend/tool/registry：项目作用域文件面与命令执行面 ──
	{
		Package: "backend/tool/registry",
		Tools:   []string{"read_file", "grep_search", "glob"},
		Decl: defaultpolicy.Decl{
			Effect:   defaultpolicy.FSRead,
			Risk:     defaultpolicy.Routine,
			PathArgs: []string{"path"},
		},
	},
	{
		Package: "backend/tool/registry",
		Tools:   []string{"write_file", "edit_file"},
		Decl: defaultpolicy.Decl{
			Effect:   defaultpolicy.FSWrite,
			Risk:     defaultpolicy.Routine,
			PathArgs: []string{"path"},
		},
	},
	{
		// 命令正文里的目标不可知（可含任意路径）：PathArgs 刻意留空——
		// "目标不可知"由 Proc 轴 + 审批轴表达，不靠猜命令文本（见 §1.4）。
		Package: "backend/tool/registry",
		Tools:   []string{"bash", "bash_bg"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.Proc,
			Risk:   defaultpolicy.Dangerous,
		},
	},
	{
		// 一批只读扇出作业：每个 path 都是真实目标，按数组参数名登记。
		Package: "backend/tool/registry",
		Tools:   []string{"read_batch"},
		Decl: defaultpolicy.Decl{
			Effect:   defaultpolicy.FSRead,
			Risk:     defaultpolicy.Routine,
			PathArgs: []string{"paths"},
		},
	},
	{
		// job_* 只读观测面：读取**本会话作业**的状态与输出（job_output 消费游标
		// 属于会话内读取），不创建也不终止进程、不写项目文件。按 FSRead 声明，
		// 使 confirm / auto_high 下不弹审批卡、plan 下仍可观测。
		Package: "backend/tool/registry",
		Tools:   []string{"job_list", "job_output"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.FSRead,
			Risk:   defaultpolicy.Routine,
		},
	},
	{
		// job_* 控制面：终止进程树（job_kill）或销项并 GC 产出（job_close），
		// 仍按 Proc 声明，confirm 档审批门槛不变。
		Package: "backend/tool/registry",
		Tools:   []string{"job_kill", "job_close"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.Proc,
			Risk:   defaultpolicy.Routine,
		},
	},
	{
		// 下级会话派发与追问属于委派面：人类确认发生在"要不要派"这一步，但
		// **跟着会话的权限档走**（2026-12-17 用户裁决："子代理派发这个权限要看
		// 父亲……如果是 dot 那么肯定全权受理；如果是 worker agent 派出来的，
		// 那么需要小于等于父代理"、"派出的工单下面审批挡位直接干掉不用，跟着
		// 权限档来"）。因此这里**不再**声明结构性 AlwaysAsk：
		//   - full             → 放行、不开卡（父全权 ⇒ 子全权）
		//   - confirm/auto_high → 仍因 Effect 触碰状态 + Risk=Dangerous 问人一次
		//   - plan             → read_only 沙箱直接拒绝
		//   - 被委派面          → ask 由 delegatedDenyAsk 折成 deny，零卡
		// AlwaysAsk 只留给真正对外 / 不可逆动作（im_send、dot_*、dot_dispatch_workers 等）。
		// 名单同 policy.DelegationTools；job_send 与 session_spawn 同一份声明。
		Package: "backend/tool/registry",
		Tools:   []string{"session_spawn", "job_send"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.FSWrite | defaultpolicy.Proc,
			Risk:   defaultpolicy.Dangerous,
		},
	},

	// ── backend/tool/computer：共享桌面（观察 / 输入注入两档风险） ──
	{
		Package: "backend/tool/computer",
		Tools:   []string{"computer_screenshot", "computer_windows", "computer_scroll_targets", "computer_wait"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.Desktop,
			Risk:   defaultpolicy.Routine,
		},
	},
	{
		// 输入注入可以点到任何前台界面（含不可逆操作）：与观察面分开定级。
		Package: "backend/tool/computer",
		Tools:   []string{"computer_click", "computer_move", "computer_drag", "computer_scroll", "computer_type", "computer_keys", "computer_focus"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.Desktop,
			Risk:   defaultpolicy.Dangerous,
		},
	},

	// ── backend/tool/browser：独立 CDP 浏览器（观察 / 交互两档风险） ──
	{
		Package: "backend/tool/browser",
		Tools:   []string{"browser_snapshot", "browser_read_page", "browser_tabs", "browser_wait", "browser_handoff"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.Net,
			Risk:   defaultpolicy.Routine,
		},
	},
	{
		Package: "backend/tool/browser",
		Tools:   []string{"browser_open", "browser_navigate", "browser_click", "browser_type", "browser_press", "browser_scroll"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.Net,
			Risk:   defaultpolicy.Dangerous,
		},
	},

	// ── backend/tool/task：待办 / 任务台账（会话内状态，项目写簇） ──
	{
		Package: "backend/tool/task",
		Tools: []string{
			"todo_init", "todo_add", "todo_done", "todo_status",
			"todolist_init", "todolist_add", "todolist_done", "todolist_status",
			"task_add", "taskadd",
			// 终态工具由 TaskTerminalProvider 注册（不经 RegisterTool），同一份声明。
			"task_complete", "task_failed", "task_needs_user_decision", "task_check_node",
		},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.FSWrite,
			Risk:   defaultpolicy.Routine,
		},
	},

	// ── backend/tool/memory：长期记忆账本 ──
	{
		Package: "backend/tool/memory",
		Tools:   []string{"memory_read", "memory_search"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.FSRead,
			Risk:   defaultpolicy.Routine,
		},
	},
	{
		Package: "backend/tool/memory",
		Tools:   []string{"memory_write"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.FSWrite,
			Risk:   defaultpolicy.Routine,
		},
	},
	{
		// 删除长期记忆 = 删除用户数据：不可逆，且结构性要求问一次。
		Package: "backend/tool/memory",
		Tools:   []string{"memory_delete"},
		Decl: defaultpolicy.Decl{
			Effect:    defaultpolicy.FSWrite,
			Risk:      defaultpolicy.Irreversible,
			AlwaysAsk: true,
		},
	},

	// ── backend/tool/schedule：定时任务看板 / 运维 ──
	{
		Package: "backend/tool/schedule",
		Tools:   []string{"scheduled_task_board"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.FSRead,
			Risk:   defaultpolicy.Routine,
		},
	},
	{
		// 写调度台账，并会在将来触发命令执行：按进程 + 危险定级。
		Package: "backend/tool/schedule",
		Tools:   []string{"scheduled_task_manage"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.FSWrite | defaultpolicy.Proc,
			Risk:   defaultpolicy.Dangerous,
		},
	},

	// ── backend/tool/websearch：出网搜索（只读检索，不开结构性审批卡）──
	//
	// 2026-12-18 用户裁决「web_search 本质不用 ask」：搜索是**读取公开信息**，
	// 不是对外投递、也不是不可逆动作——"问一次"在这里只是噪音（真正撤不回来的是
	// "已经发出去"）。因此这里**不声明** AlwaysAsk：
	//   - full 档    → 放行、不开卡（full_access 含 Net，审批档 never）
	//   - 非 full 档 → 被沙箱效果表拒绝（workspace_write / read_only 不含 Net，
	//                  reason=effect_not_allowed），**不是开卡**
	//   - 被委派面   → 同上：AllowNet 恒 false 且沙箱上限 workspace_write → 拒绝、零卡
	// AlwaysAsk 只留给真正对外 / 不可逆 / 本地控制面动作（im_send、memory_delete、
	// dot_*、dot_dispatch_workers 等）。
	{
		Package: "backend/tool/websearch",
		Tools:   []string{"web_search"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.Net,
			Risk:   defaultpolicy.Routine,
		},
	},

	// ── backend/tool/review：请求 GUI 打开待审阅文件（只读浏览） ──
	{
		Package: "backend/tool/review",
		Tools:   []string{"show_files"},
		Decl: defaultpolicy.Decl{
			Effect:   defaultpolicy.FSRead,
			Risk:     defaultpolicy.Routine,
			PathArgs: []string{"files[].path"},
		},
	},

	{
		// 里程碑拓扑（B6）：session 自己的里程碑声明/更新（新子会话路径，不依赖 teamwork）。
		Package: "backend/tool/registry",
		Tools:   []string{"goal_milestone"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.FSWrite,
			Risk:   defaultpolicy.Routine,
		},
	},
	{
		// Agent Profile 目录读面（M4）。
		Package: "backend/engine/agentprofile",
		Tools:   []string{"agent_list", "agent_get"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.FSRead,
			Risk:   defaultpolicy.Routine,
		},
	},
	{
		// Agent Profile 目录写面（M4）。
		Package: "backend/engine/agentprofile",
		Tools:   []string{"agent_create", "agent_update", "agent_delete"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.FSWrite,
			Risk:   defaultpolicy.Routine,
		},
	},

	// ── boot/sessiondapp：产品工具面（引用读面 / 能力面 / goal / 看板 / IM） ──
	{
		Package: "boot/sessiondapp",
		Tools: []string{
			"read_tool_result", "read_plan", "read_compressed_turn", "search_history",
			"project_board_read", "plugins_list", "skills_list", "mcp_list",
			"goal_status", "get_time",
			// skill_activate 读技能目录、只改本会话 ActiveSkills：不写项目文件，
			// 计划模式（只读）下仍需可用。
			"skill_activate",
			"media_parse",
			// Dot 管家只读检索面（v30 M2 批次一/二 + M2 尾巴 + M3）：跨会话主观摘要
			// 定位 / 分片 grep / 只读总结 / 公共职责名录 / 自身任务 KV 看板。全部只读
			// 索引与共享分片（FSRead；名录与看板刻意不含他人私有面）。
			"dot_session_digest_lookup", "dot_chat_grep", "dot_chat_inspect", "dot_roster", "dot_task_board",
		},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.FSRead,
			Risk:   defaultpolicy.Routine,
		},
	},
	{
		// 写会话 / 项目派生状态：压缩记录、项目知识、goal 治理台账。
		Package: "boot/sessiondapp",
		Tools:   []string{"compact_context", "project_refresh", "goal_begin", "goal_update", "goal_done"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.FSWrite,
			Risk:   defaultpolicy.Routine,
		},
	},
	{
		// ask_approve 不改任何持久事实（只发起一次向人的请求）：按最小能力
		// FSRead 声明，保证只读模式（计划模式）下仍可用。
		Package: "boot/sessiondapp",
		Tools:   []string{"ask_approve"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.FSRead,
			Risk:   defaultpolicy.Routine,
		},
	},
	{
		// 改变能力面本身：会装载插件/技能并可能拉起 MCP 子进程。
		Package: "boot/sessiondapp",
		Tools:   []string{"switch_plugin", "switch_mode", "plugins_reload"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.Proc,
			Risk:   defaultpolicy.Dangerous,
		},
	},
	{
		// 冷启动 / 注册 MCP server：创建子进程。
		Package: "boot/sessiondapp",
		Tools:   []string{"mcp_create", "mcp_load"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.Proc,
			Risk:   defaultpolicy.Dangerous,
		},
	},
	{
		// 脚手架写盘（plugin 目录 / SKILL.md）：可回退的项目写。
		Package: "boot/sessiondapp",
		Tools:   []string{"plugin_create", "skill_create"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.FSWrite,
			Risk:   defaultpolicy.Routine,
		},
	},
	{
		// 对外发送 IM 消息：出网且不可撤回（对外），结构性要求问一次。
		Package: "boot/sessiondapp",
		Tools:   []string{"im_send"},
		Decl: defaultpolicy.Decl{
			Effect:    defaultpolicy.Net,
			Risk:      defaultpolicy.Irreversible,
			AlwaysAsk: true,
		},
	},
	{
		// Dot 传唤另一 Dot 与群聊管理（v30 M2 二批，S08）：经本地 hub 建/复用会话并
		// 投递开场白——属于本地多 Agent 控制面（Effect=Proc, Risk=Dangerous, AlwaysAsk=true），
		// 在默认 confirm 档位下
		// 走审批询问而非被 Net 沙箱硬拒绝。
		Package: "boot/sessiondapp",
		Tools:   []string{"dot_summon", "dot_chat_create", "dot_chat_invite", "dot_chat_leave"},
		Decl: defaultpolicy.Decl{
			Effect:    defaultpolicy.Proc,
			Risk:      defaultpolicy.Dangerous,
			AlwaysAsk: true,
		},
	},
	{
		// 任务派发控制面（v30 M3，裁决 11/13/14，S13/S22/S23）：经本地 hub 派发
		// Worker 会话、级联刹停在途工作、携人类锚点提权续跑。属本地多 Agent 控制面
		// （Proc + Dangerous + AlwaysAsk），
		// 确保默认 confirm 档位下经用户确认即可派发，不被 Net 沙箱硬拒绝。
		Package: "boot/sessiondapp",
		Tools:   []string{"dot_dispatch_workers", "dot_cancel_dispatch", "dot_resume_worker"},
		Decl: defaultpolicy.Decl{
			Effect:    defaultpolicy.Proc,
			Risk:      defaultpolicy.Dangerous,
			AlwaysAsk: true,
		},
	},
	{
		// 泛化通信拓扑按行只读拉取（Notification-Pointer）：纯只读、受拓扑边鉴权与 watermark 约束。
		Package: "backend/tool/registry",
		Tools:   []string{"read_topology_log"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.FSRead,
			Risk:   defaultpolicy.Routine,
		},
	},
	{
		// 泛化通信拓扑与领域蜂群协调面（domain_swarm / topology_send / topology_broadcast）：
		// 不写用户工作区文件、不执行外部命令、不提升权限上限，仅操作 Hub 拓扑元数据与轻量
		// Mailbox 信封（<=200B）；与 ask_approve / job_list 同口径按 FSRead + Routine 声明，
		// 避免 confirm / auto_high 模式下高频弹「高风险」人工确认卡。
		Package: "backend/tool/registry",
		Tools:   []string{"topology_send", "topology_broadcast", "domain_swarm"},
		Decl: defaultpolicy.Decl{
			Effect: defaultpolicy.FSRead,
			Risk:   defaultpolicy.Routine,
		},
	},
}

// DynamicToolDecl 是**运行时注册工具**（MCP server 工具、由插件/第三方在装配后
// 注入的工具）的保守声明：宿主不知道它真正碰什么，按最坏情况收窄。
//
// 必须保守而不是"没声明就算了"：这些工具是模型可直接调用的能力，静默降级等于
// 把权限判据交给工具自述。注册适配器登记时会打一条启动日志（不静默）。
func DynamicToolDecl() defaultpolicy.Decl {
	return defaultpolicy.Decl{
		Effect: defaultpolicy.Proc,
		Risk:   defaultpolicy.Dangerous,
	}
}

var (
	toolDeclIndexOnce sync.Once
	toolDeclIndex     map[string]defaultpolicy.Decl
)

func buildToolDeclIndex() {
	toolDeclIndex = make(map[string]defaultpolicy.Decl, len(toolDeclRows))
	for _, row := range toolDeclRows {
		for _, name := range row.Tools {
			toolDeclIndex[name] = cloneDecl(row.Decl)
		}
	}
}

// LookupToolDecl 返回某静态工具名的事实声明。
//
// 未命中返回 false（调用方必须把它当作"未声明"，不许猜）。返回值是副本，
// 调用方修改 PathArgs 不会污染表本体。
func LookupToolDecl(name string) (defaultpolicy.Decl, bool) {
	toolDeclIndexOnce.Do(buildToolDeclIndex)
	decl, ok := toolDeclIndex[name]
	if !ok {
		return defaultpolicy.Decl{}, false
	}
	return cloneDecl(decl), true
}

// AllToolDeclRows 返回声明表的深拷贝（诊断 / 用例 / 交付清单读面）。
func AllToolDeclRows() []ToolDeclRow {
	rows := make([]ToolDeclRow, 0, len(toolDeclRows))
	for _, row := range toolDeclRows {
		copied := ToolDeclRow{Package: row.Package, Decl: cloneDecl(row.Decl)}
		copied.Tools = append([]string(nil), row.Tools...)
		rows = append(rows, copied)
	}
	return rows
}

// DeclaredToolNames 返回声明表里的全部静态工具名（稳定排序的拷贝）。
func DeclaredToolNames() []string {
	rows := AllToolDeclRows()
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		names = append(names, row.Tools...)
	}
	sort.Strings(names)
	return names
}

// MissingDeclError 把"已注册但未声明"的工具名折成启动失败错误。
//
// 文案必须点名工具：fail-closed 的价值在于**立即可见**，只报"有工具没声明"
// 会让人重新翻源码找是哪几个。
func MissingDeclError(missing []string) error {
	names := append([]string(nil), missing...)
	sort.Strings(names)
	return fmt.Errorf(
		"权限声明缺失（启动失败，fail-closed）：%d 个已注册工具没有 defaultpolicy.Decl：%s。"+
			"请在 backend/limit/policy/decls.go 的声明表里按注册包补一行；"+
			"运行时动态注册的工具（MCP 等）必须经注册适配器登记保守声明，不得静默",
		len(names), strings.Join(names, ", "))
}

func cloneDecl(decl defaultpolicy.Decl) defaultpolicy.Decl {
	if len(decl.PathArgs) > 0 {
		decl.PathArgs = append([]string(nil), decl.PathArgs...)
	}
	return decl
}
