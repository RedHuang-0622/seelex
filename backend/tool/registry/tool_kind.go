package registry

// tool_kind.go — 工具能力类别（kind）的**唯一判据**。
//
// 生态位：`KindOf` 是"工具名 → 能力类别"这一判据在仓库里的**唯一落点**。所有对外
// 投影（`dto.SubagentToolEvent` / `dto.SubagentTool` / `dto.RoleToolActivity` /
// `protocol.ToolCall` 的 Kind 字段）只许调用本函数取值，禁止在任何其他文件复制
// 前缀判断或另写第二份判据（AGENTS.md §8.3：一份判据 = 一处函数）。
//
// 词表（对外 wire 词，空串 = 未知，前端按空回退）：
//
//	"read" | "write" | "bash" | "computer" | "async" | "web" | "plugin" | ""
//
// 归类口径（按工具名族）：
//   - read：只读文件/搜索/系统信息/派生投影（read_file / grep_search / glob /
//     read_batch / get_time / read_plan / memory 读面 / todo 状态面 / *_history）；
//   - write：写文件 / 记忆账本写入面 / 待办写面（write_file / edit_file /
//     memory_write|delete / todo_* 写面 / task_add / compact_context）；
//   - bash：命令执行族（bash / bash_bg / bg_manage）；
//   - computer：外设操作，**前缀族** computer_*（新增外设工具零登记自动落位）；
//   - async：任务/派生/作业编排控制流（fork_subagents / jobs_manage / task_* 终态面 /
//     team_* 编排 / goal_* 治理 / ask_approve）；
//   - web：互联网检索（web_search 及 web_ 前缀兜底）；
//   - plugin：MCP/插件/技能网关域（mcp_* / plugins_* / plugin_* / skills_* / skill_* /
//     switch_plugin / switch_mode，以及 Seele MCP provider 的动态工具名
//     `server__tool` 形态）。
//
// 判据顺序即优先级：**精确表 → 前缀规则 → MCP 动态形态 → 未知名空串**。
// 精确表先于前缀兜底，因此 task_add（写）不会被 task_ → async 的兜底吞掉，
// goal_status（读）不会被 goal_ → async 的兜底吞掉。

// 工具能力类别词表（对外 wire 词；常量即契约，不许另造别名）。
const (
	// KindRead 是只读能力（浏览/搜索/取数，不改共享状态）。
	KindRead = "read"
	// KindWrite 是写能力（写文件/写账本/写会话状态）。
	KindWrite = "write"
	// KindBash 是命令执行能力。
	KindBash = "bash"
	// KindComputer 是桌面/外设操作能力（computer_* 前缀族）。
	KindComputer = "computer"
	// KindAsync 是编排控制流能力（任务终态/派生子代理/作业管理）。
	KindAsync = "async"
	// KindWeb 是互联网检索能力。
	KindWeb = "web"
	// KindPlugin 是 MCP/插件/技能网关能力。
	KindPlugin = "plugin"
)

// toolKindByName 是已知工具名的精确归类表（本判据的**唯一**精确面）。
// 键用既有名字常量可复用的就复用；没有常量的（分散在各域注册处）用字面量，
// 注册面改动时这里同步一行即可。
var toolKindByName = map[string]string{
	// ── read ────────────────────────────────────────────────────────
	ReadFileToolName:       KindRead,
	GrepSearchToolName:     KindRead,
	GlobToolName:           KindRead,
	"read_batch":           KindRead,
	"get_time":             KindRead,
	"read_plan":            KindRead,
	"read_tool_result":     KindRead,
	"read_compressed_turn": KindRead,
	"search_history":       KindRead,
	"show_files":           KindRead,
	"project_board_read":   KindRead,
	"memory_read":          KindRead,
	"memory_search":        KindRead,
	"todo_status":          KindRead,
	"todolist_status":      KindRead,
	"goal_status":          KindRead,
	// ── write ───────────────────────────────────────────────────────
	WriteFileToolName: KindWrite,
	EditFileToolName:  KindWrite,
	"memory_write":    KindWrite,
	"memory_delete":   KindWrite,
	"todo_init":       KindWrite,
	"todo_add":        KindWrite,
	"todo_done":       KindWrite,
	"todolist_init":   KindWrite,
	"todolist_add":    KindWrite,
	"todolist_done":   KindWrite,
	"task_add":        KindWrite,
	"taskadd":         KindWrite,
	"project_refresh": KindWrite,
	"compact_context": KindWrite,
	// ── bash ────────────────────────────────────────────────────────
	BashToolName:     KindBash,
	"bash_bg":        KindBash,
	bgManageToolName: KindBash,
	// ── async（编排控制流）───────────────────────────────────────────
	"fork_subagents":           KindAsync,
	"jobs_manage":              KindAsync,
	"task_complete":            KindAsync,
	"task_failed":              KindAsync,
	"task_needs_user_decision": KindAsync,
	"task_check_node":          KindAsync,
	"ask_approve":              KindAsync,
	"goal_begin":               KindAsync,
	"goal_update":              KindAsync,
	"goal_done":                KindAsync,
	// ── web ─────────────────────────────────────────────────────────
	"web_search": KindWeb,
	// ── plugin（MCP/插件/技能网关域）─────────────────────────────────
	"mcp_list":       KindPlugin,
	"mcp_create":     KindPlugin,
	"mcp_load":       KindPlugin,
	"plugins_list":   KindPlugin,
	"plugins_reload": KindPlugin,
	"plugin_create":  KindPlugin,
	"switch_plugin":  KindPlugin,
	"switch_mode":    KindPlugin,
	"skills_list":    KindPlugin,
	"skill_activate": KindPlugin,
	"skill_create":   KindPlugin,
}

// toolKindPrefixes 是前缀族的归类规则（顺序即优先级；computer 必须最先，
// 它是纯前缀族，不存在精确覆盖）。团队编排族 team_ 兜底 async：team_* 全族
// 改的都是"团队顺序与作业"这条循环控制流（见 limit/policy 的 ctl 组口径）。
var toolKindPrefixes = []struct {
	prefix string
	kind   string
}{
	{"computer_", KindComputer},
	{"mcp_", KindPlugin},
	{"plugins_", KindPlugin},
	{"plugin_", KindPlugin},
	{"skills_", KindPlugin},
	{"skill_", KindPlugin},
	{"web_", KindWeb},
	{"task_", KindAsync},
	{"team_", KindAsync},
	{"goal_", KindAsync},
}

// KindOf 给出工具名的能力类别（对外投影统一从这里取 kind）。
// 判据顺序：精确表 → 前缀规则 → MCP 动态工具形态（`server__tool`）→ 空串。
// 未知名返回空串（"没有值"不是"猜一个类"），前端据此回退。
func KindOf(toolName string) string {
	if toolName == "" {
		return ""
	}
	if kind, ok := toolKindByName[toolName]; ok {
		return kind
	}
	for _, rule := range toolKindPrefixes {
		if len(toolName) > len(rule.prefix) && toolName[:len(rule.prefix)] == rule.prefix {
			return rule.kind
		}
	}
	// Seele MCP provider 的动态工具名是 `serverName__toolName`（见 Seele
	// tools/mcp/provider.go 的 entryName 拼接）；宿主不逐个登记 MCP 工具，
	// 按"名字里有 __ 分隔"识别为插件网关面。
	if containsMCPNameSeparator(toolName) {
		return KindPlugin
	}
	return ""
}

// containsMCPNameSeparator 报告名字是否带 MCP 动态工具的 `__` 分隔形态。
func containsMCPNameSeparator(name string) bool {
	for i := 0; i+1 < len(name); i++ {
		if name[i] == '_' && name[i+1] == '_' {
			return true
		}
	}
	return false
}
