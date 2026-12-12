package shared

import "sort"

// RoleAssembly 是一张**角色装配表**：角色差异只以数据形式出现在这里。
//
// 内核（boot/sessiondapp）只读字段、不读角色名：生产文件里没有角色常量，也没有
// 按角色比较的分支；层差异只允许出现在本表与内核读表字段的调用点
// （AGENTS.md §8.5「装配优先于继承」）。
//
// 为什么放在 boot/shared 而不是新开角色包（2026-12-06 裁决）：
// e2e 的二进制闭包门禁 `count=180` = `sessiondClosureMax=180`，
// 任何新包都会让 TestSessiondBinaryClosureRatchet 变红，而 plan 禁止为转绿上调上限；
// 本包已在两个二进制的闭包里，且本就是角色词表的事实源。
//
// 字段分四组：身份与校验面、生命周期面、装配面、调用面。装配链
// （boot/sessiondapp/sessiond_assembly.go）按装配面字段守卫；M1b 三张表全开，
// M5/M6 按角色收窄。
type RoleAssembly struct {
	// Role 是本表登记的角色名（与 --role 的取值逐字相同；查表键）。
	Role string
	// AppName 是本进程自检读数里的二进制名。
	AppName string

	// —— 校验面（normalizeSessiond / resolveTeammateWiring 按字段判，不按角色判）——
	// RequiresParent：缺 --parent-upid 即拒（子会话不许无父）。
	RequiresParent bool
	// RejectsParent：带 --parent-upid 即拒（顶层会话没有父）。
	RejectsParent bool
	// AcceptsKindTeammate：接受 --kind=teammate（兼容一版，归一为 subagent + bound）。
	AcceptsKindTeammate bool
	// AcceptsPersistence：接受 --persistence（ephemeral|bound）。
	AcceptsPersistence bool
	// AcceptsAssemblyFlags：接受 --plugin/--system-prompt*/--permission-group/
	// --model-policy/--role-name 这组装配单体旗标。
	AcceptsAssemblyFlags bool
	// NestingGate：嵌套闸门（本进程已是子会话则拒绝再派生）。
	NestingGate bool
	// MasterSpec：--spec 只允许 Dot master 形态。
	MasterSpec bool
	// TeammateSpec：--spec 走员工装配面。
	TeammateSpec bool

	// —— 生命周期面 ——
	// SubsessionScope：会话写作用域用 SubsessionScope（否则 SessionScope）。
	SubsessionScope bool
	// SubsessionIdentity：register 时带 parent 块（子会话身份）。
	SubsessionIdentity bool
	// SelfIsSubsession：spawner 认为"本进程自己算一层"（子进程祖先层数 +1、派生早拒）。
	SelfIsSubsession bool
	// SubsessionScene：回合最外层打子会话场景标记（进度帧的锚点）。
	SubsessionScene bool
	// ReportsSubsessionProgress：进度帧接宿主上报口；否则显式 Disable 并留原因。
	ReportsSubsessionProgress bool
	// WatchesParentProcess：父进程没了就 drain 退出（强杀兜底）。
	WatchesParentProcess bool
	// EphemeralWorkspaceCleanup：关机时删临时工作区（仅 ephemeral 持久化）。
	EphemeralWorkspaceCleanup bool
	// TeammateTurnFace：员工回合执行器（TeammateTurnRunner）。
	TeammateTurnFace bool
	// MasterTurnPluginsFromWiring：master 回合按 wiring.Plugins 相交；
	// 纯管家进程不交（身份包只提供人设，不按工程插件 include 列表裁剪）。
	MasterTurnPluginsFromWiring bool
	// StewardToolWhitelist：工具面按纯管家白名单物理拔手。
	StewardToolWhitelist bool

	// —— 装配面（M1b：三张表全开；M5/M6 按角色收窄）——
	// RegisterBuiltinTools：注册内建工具面（read_file/write_file/bash/glob/grep 族）。
	RegisterBuiltinTools bool
	// ActivateDefaultPlugin：激活宿主默认插件。
	ActivateDefaultPlugin bool
	// AttachSubSessionStore：把子会话记录存储挂进执行面。
	AttachSubSessionStore bool
	// RegisterProductTools：注册产品工具面（get_time/web_search/mcp_*/switch_*/ask_approve 等）。
	RegisterProductTools bool
	// RegisterScheduledTaskTools：注册定时任务运维工具面。
	RegisterScheduledTaskTools bool
	// RegisterAgentProfileTools：装配 Agent Profile 目录与 agent_* 工具面。
	RegisterAgentProfileTools bool
	// InstallDispatchPort：装跨进程派发端口（subagents_dispatch / goal_done 的在飞门禁）。
	InstallDispatchPort bool
	// AssembleTeamwork：装 teamwork 后端（goal_*/team_*/subagent_*/subagents_*）。
	AssembleTeamwork bool
	// SubsessionProgressReporter：建子会话进度上报器并接工具活动回调。
	SubsessionProgressReporter bool
	// RegisterGoalTools：注册 goal_begin/update/status/done。
	RegisterGoalTools bool
	// RegisterChildSessionTools：注册下级会话工具面（session_spawn / job_send）。
	// 只有能派发下级的角色为真；subsession 受嵌套闸门约束，不装。
	RegisterChildSessionTools bool
	// RegisterSkillActivateTool：注册 skill_activate。
	RegisterSkillActivateTool bool
	// ScheduledTaskCapability：注册调度能力并恢复已落盘的定时任务。
	ScheduledTaskCapability bool
	// InstallSubsessionSpawner：装配本地子会话进程派生器（D4：Dot 派发走 hub dot.dispatch.*，不装本地 spawner）。
	InstallSubsessionSpawner bool
	// AssembleDream：装配 dream/memory 命令面（D1c / Q4：除 subsession 外所有角色都需要）。
	AssembleDream bool

	// —— 调用面 ——
	// Methods 是本角色提供的 host.invoke 方法名（与 application/hub 的
	// UnitMethod* 常量逐字相同；e2e 的门禁用例把两者钉在一起）。
	// 表里没登记的协议方法由内核装成显式失败（NotProvided），不许静默成功。
	Methods []string
}

// allHostInvokeMethods 是宿主调用面的协议方法全集（11 组 44 个）。
//
// M1 基线：三张表都声明全集——查表不改变行为（裁剪发生在 M5/M6）。
var allHostInvokeMethods = []string{
	// 读面（session.snapshot / session.history / session.events）
	"session.snapshot", "session.history", "session.events",
	// 目标面
	"goal.pause", "goal.continue",
	// 子代理详情
	"execution.subagent_detail",
	// P1：工具记录板 / 引用结果 / 角色会话读
	"tool_record.board", "reference.tool_result", "role_session.read",
	// P1B：账号读面与工作区读
	"account.list", "account.select", "account.balance", "workspace.read",
	// P2：会话聊天面
	"queue.reorder", "queue.recall", "session.edit_and_fork", "history.search",
	"prompt.optimize", "conversation.view", "conversation.chat", "conversation.recover",
	// P3：权限策略
	"policy.read", "policy.write",
	// P4：工作区写 / 媒体 / 工作项 / 调度
	"workspace.write", "media.attach", "media.resolve", "media.read",
	"media.attach_document", "media.resolve_document", "media.read_document",
	"work_item.board", "work_item.write", "schedule.list", "schedule.edit",
	// P5：账号管理
	"account.details", "account.upsert", "account.delete", "account.window",
	// P6：会话生命周期
	"session.fork", "session.delete", "session.archive", "session.meta",
	// 设置面（无条件广播，必须每个已注册宿主都提供）
	"settings.apply", "settings.snapshot",
}

// dotHostInvokeMethods 是 Dot 纯管家宿主的调用面（plan §2.4.6 Q2 取证结论）：
// 仅保留存在可达路径的方法；裁掉的工程/工作区/目标/调度方法由内核装成显式 NotProvided（D11 / E5）。
var dotHostInvokeMethods = []string{
	// 读面
	"session.snapshot", "session.history", "session.events",
	// P1：工具记录板（每次快照无条件刷新）
	"tool_record.board",
	// P1B：账号与工作区读面（设置弹窗 + split 快照）
	"account.list", "account.balance", "workspace.read",
	// P2：会话聊天面
	"queue.reorder", "queue.recall", "session.edit_and_fork", "history.search",
	"prompt.optimize", "conversation.view", "conversation.chat", "conversation.recover",
	// P3：权限策略（设置弹窗可达）
	"policy.read", "policy.write",
	// P4：媒体附件面（composer 在 dots 形态可见）
	"media.attach", "media.resolve", "media.read",
	"media.attach_document", "media.resolve_document", "media.read_document",
	// P5：账号管理（设置弹窗可达；account.delete 证据不足按必需保留）
	"account.details", "account.upsert", "account.delete", "account.window",
	// P6：仅保留 session.delete（dot_sessions_rpc.go:140）
	"session.delete",
	// 设置面（无条件广播，必须保留）
	"settings.apply", "settings.snapshot",
}

// sessionRoleAssembly 是工程会话宿主（缺省角色）。
var sessionRoleAssembly = RoleAssembly{
	Role:                        SessiondRoleSession,
	AppName:                     "seelex-sessiond",
	RejectsParent:               true,
	MasterSpec:                  true,
	MasterTurnPluginsFromWiring: true,
	RegisterBuiltinTools:        true,
	ActivateDefaultPlugin:       true,
	// B9 切换：session 角色不再装进程内派发执行面与 teamwork。派活改走作业契约
	// （session_spawn / job_* / goal_milestone），下级由 hub 拉起；这几项留给 subsession
	// 角色，直到 B10 整批删除实现。
	AttachSubSessionStore:      false,
	RegisterProductTools:       true,
	RegisterScheduledTaskTools: true,
	RegisterAgentProfileTools:  true,
	InstallDispatchPort:        false,
	AssembleTeamwork:           false,
	SubsessionProgressReporter: false,
	RegisterGoalTools:          true,
	RegisterChildSessionTools:  true,
	RegisterSkillActivateTool:  true,
	ScheduledTaskCapability:    true,
	InstallSubsessionSpawner:   false,
	AssembleDream:              true,
	Methods:                    allHostInvokeMethods,
}

// subsessionRoleAssembly 是子会话宿主（一进程一活）。
var subsessionRoleAssembly = RoleAssembly{
	Role:                       SessiondRoleSubsession,
	AppName:                    "seelex-sessiond",
	RequiresParent:             true,
	AcceptsKindTeammate:        true,
	AcceptsPersistence:         true,
	AcceptsAssemblyFlags:       true,
	NestingGate:                true,
	TeammateSpec:               true,
	SubsessionScope:            true,
	SubsessionIdentity:         true,
	SelfIsSubsession:           true,
	SubsessionScene:            true,
	ReportsSubsessionProgress:  true,
	WatchesParentProcess:       true,
	EphemeralWorkspaceCleanup:  true,
	TeammateTurnFace:           true,
	RegisterBuiltinTools:       true,
	ActivateDefaultPlugin:      true,
	AttachSubSessionStore:      true,
	RegisterProductTools:       true,
	RegisterScheduledTaskTools: true,
	RegisterAgentProfileTools:  true,
	InstallDispatchPort:        true,
	AssembleTeamwork:           true,
	SubsessionProgressReporter: true,
	RegisterGoalTools:          true,
	RegisterSkillActivateTool:  true,
	ScheduledTaskCapability:    true,
	InstallSubsessionSpawner:   true,
	Methods:                    allHostInvokeMethods,
}

// dotRoleAssembly 是 Dot 纯管家宿主（M5：仅装白名单工具与 Q2 必需调用面，零工程死重量）。
var dotRoleAssembly = RoleAssembly{
	Role:                      SessiondRoleDotSession,
	AppName:                   "seelex-dot-sessiond",
	RejectsParent:             true,
	MasterSpec:                true,
	StewardToolWhitelist:      true,
	RegisterChildSessionTools: true,
	AssembleDream:             true,
	Methods:                   dotHostInvokeMethods,
}

// roleAssemblyOrder 是登记顺序：查表与报错文案都按它（缺省角色排在第一）。
var roleAssemblyOrder = []RoleAssembly{
	sessionRoleAssembly,
	subsessionRoleAssembly,
	dotRoleAssembly,
}

// DefaultRoleAssembly 返回缺省角色的装配表（--role 缺席时用它）。
func DefaultRoleAssembly() RoleAssembly { return sessionRoleAssembly }

// RoleAssemblyFor 按角色名查装配表（未登记 = false）。
func RoleAssemblyFor(role string) (RoleAssembly, bool) {
	for _, table := range roleAssemblyOrder {
		if table.Role == role {
			return table, true
		}
	}
	return RoleAssembly{}, false
}

// RoleAssemblyRoles 返回已登记的角色名（登记顺序）。
func RoleAssemblyRoles() []string {
	roles := make([]string, 0, len(roleAssemblyOrder))
	for _, table := range roleAssemblyOrder {
		roles = append(roles, table.Role)
	}
	return roles
}

// ProtocolInvokeMethods 返回全部角色装配表声明的调用面方法并集（去重、排序）。
//
// 内核用它判断"这个方法协议里有、但本角色没登记"→ 装显式失败（NotProvided）；
// 协议里根本没有的方法仍然按未知方法处理。
func ProtocolInvokeMethods() []string {
	seen := make(map[string]struct{}, len(allHostInvokeMethods))
	out := make([]string, 0, len(allHostInvokeMethods))
	for _, table := range roleAssemblyOrder {
		for _, method := range table.Methods {
			if _, ok := seen[method]; ok {
				continue
			}
			seen[method] = struct{}{}
			out = append(out, method)
		}
	}
	sort.Strings(out)
	return out
}

// SubsessionChildRole 是 spawn 侧写进子进程 argv 的角色名。
//
// 它是**派工契约**（子进程是什么角色），不是本进程的角色分支：内核只把它拼进
// argv 与早拒文案，不据此分叉行为。
const SubsessionChildRole = SessiondRoleSubsession
