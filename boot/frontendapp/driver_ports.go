package frontendapp

// driver_ports.go —— **形态无关的驱动端口折法**（P1），也是 D17 说的“**一份**声明”。
//
// 一件事只有一处：`*hubclient.Client` 同时满足 `driver/port` 的几个接口（编译期断言在
// 本文件末尾），装配表按接口交出**同一份指针**。TUI、GUI、headless 都从这里取，
// 不再各自声明同形折端口表。
//
// 依赖纪律：本文件只认识 `driver/*`（不得 import application/backend/store ——
// `test/driver_imports_test.go` 的文件级门禁钉着）。驱动形态的整个意义就是
// **前端二进制里没有引擎**。
//
// 两条自我约束（D17 + plan §5.2-4）：
//  1. **不摆空字段**：每一格都必须是今天真交得出来的实现。`driver/port` 里另外 34 个
//     接口在线上还没有方法（W4 的协议面才补），本批一格都不放——字段存在但没人读就是
//     装饰，`Complete()` 时代的两难（要么当缺、要么忽略）会原样回来。逐格的
//     "接/不接/下批接"台账在 `test/driver_ports_grade_test.go`，那份门禁会在
//     "线上实现出现了但字段没加"时立刻红。
//  2. **分组不平铺**：按板侧 unit 排（plan §2.1 的 unit 映射表），一格一行注释，
//     关键/边缘按 D7 逐格标（见下面 `driverPortGrades`）。

import (
	"fmt"

	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// DriverPorts 是一个驱动（GUI / TUI / headless）从**一条已握手的板连接**上
// 取到的全部端口。分组按板侧 unit，一个 unit 一段。
type DriverPorts struct {
	// —— sessionunit：会话的生命周期与驻留（`application/session/*` 的板侧窄接口）——

	// Catalog 是 `session.list` 的投影：列会话、挑一个进。
	Catalog port.Catalog
	// Reads 是 `session.snapshot` / `session.history`：把对话画出来的两格。
	Reads port.Reads
	// EventReads is the durable gap-recovery reader (`session.events`).
	EventReads port.EventReads
	// Lifecycle 是会话生命周期的**命令面**：`session.create` / `session.resume` /
	// `session.evict` / `session.pin|unpin`。每条都回一份可判读的事实（索引行 /
	// epoch / 淘汰后状态），不把回执压成 error——跨进程之后驱动问不到 owner 内部。
	Lifecycle port.SessionLifecycle

	// —— turnunit：一轮输入的接受、取消与待批裁决 ——

	// Turns 是 `turn.on` / `turn.off`：提交与中止（回执只表示受理，D16）。
	Turns port.Turns
	// Answers 是 `interaction.answer`：裁决待批项。
	Answers port.Answers
	// Orphans 是 `orphan.list` / `orphan.dispose`：无主审批卡的读/处置面。
	// 是不是孤儿的**判定**在板子（盘面事实 + 活宿主表），驱动只画板子给的依据。
	Orphans port.OrphanDisposals

	// —— boardunit：板自身事实（在册 / 推送 / 收尾），不含任何领域判据 ——

	// Observations 是 `observer.register` / `observer.ack`：推送面。
	Observations port.Observations
	// Residency 是"整台机器收工"的口：`board.shutdown`。托盘"退出"用它，别处不用。
	Residency port.Residency
	// Dots 是 `dot.list`（v26）：Dot 注册表读面。im 驱动拿它做渠道路由；
	// GUI 管理面板也消费它。写面（dot.edit 显式管理动作）是 DotActions。
	Dots port.Dots
	// DotActions 是 `dot.edit`（v26）：Dot 的显式写面（create/delete/bind/
	// unbind/start/stop）。GUI Dot 管理面板消费；im 驱动不写（绑定归管理面）。
	DotActions port.DotActions
	// DotPointers 是 `dot.session.*` / `dot.share` / `dot.revoke`（v29）：Dot 指针管辖面。
	DotPointers port.DotPointers
	// PromptOptimizer 是 `prompt.optimize`（v30 M4/D11）：提示词优化隧道面。
	PromptOptimizer port.PromptOptimizer
	// DotTaskBoard 是 `dot.dispatch.list`（v30 M4/S19）：Dot 任务 KV 看板读面。
	DotTaskBoard port.DotTaskBoard
	// DotChatSessions 是 `dot.chat.list`（v30 M4/S19）：Dot 聊天窗口读面。
	DotChatSessions port.DotChatSessions
	// Telemetry 是 `telemetry.configure` / `telemetry.status`：外挂监控控制与状态面。
	Telemetry port.Telemetry
	// ToolCapabilities 是 `runtime.tool_capabilities` / `.set`：工具族开关面。
	ToolCapabilities port.ToolCapabilityActions
	// BrowserProjection 是 `browser.action`：受控浏览器投影、直接键鼠输入与人工接管面。
	BrowserProjection port.BrowserProjectionActions

	// —— subagentunit：子代理的同源投影 ——

	// Subagents 是 `execution.subagent_list`：Alt+S 面板的列表。
	Subagents port.Subagents

	// GoalActions is the explicit-session protocol shape behind port.Goals.
	GoalActions           port.GoalActions
	ToolRecordActions     port.ToolRecordActions
	ReferenceActions      port.ReferenceActions
	RoleSessionActions    port.RoleSessionActions
	AccountViewActions    port.AccountViewActions
	WorkspaceReadActions  port.WorkspaceReadActions
	Queue                 port.Queue
	MessageEdit           port.MessageEdit
	Conversation          port.ConversationSessions
	HistorySearchActions  port.HistorySearchActions
	SwitchActions         port.SwitchActions
	RoleSettings          port.RoleSettings
	WorkspaceWriteActions port.WorkspaceWriteActions
	MediaActions          port.MediaActions
	WorkItemActions       port.WorkItemActions
	ScheduledTaskActions  port.ScheduledTaskActions
	SessionSubmitter      port.SessionSubmitter
	AccountActions        port.AccountActions
	SessionForker         port.SessionForker
	SessionDeleter        port.SessionDeleter
	SessionArchiver       port.SessionArchiver
	SessionMetaWriter     port.SessionMetaWriter
}

// driverPortLevel 是 D7 的两档：关键（缺了不能运行）与边缘（缺了降级 + 说原因）。
type driverPortLevel int

const (
	driverPortCritical driverPortLevel = iota
	driverPortOptional
)

// driverPortGrade 是聚合体一格的**分级卡**：名字、所属 unit、关键/边缘、缺了会怎样。
//
// 分级只在这张表里说一次（plan §5.2-2 边界唯一性），`Critical()` / `Optional()` 从它
// 派生；`isSet` 让"这一格有没有交出来"和"这一格叫什么"也同源——加一格忘了加卡，
// `Critical()+Optional()` 的格数就对不上结构体字段数（`boot/residency_test.go` 与
// `test/driver_ports_grade_test.go` 两处都钉着这一点）。
type driverPortGrade struct {
	name   string
	unit   string
	level  driverPortLevel
	breaks string // 缺了会怎样（人话）：关键格说"做不到什么"，边缘格说"哪块退场"。
	isSet  func(DriverPorts) bool
}

// PortGrade is the read-only diagnostics view of one graded driver port.
type PortGrade struct {
	Name     string
	Unit     string
	Critical bool
	Breaks   string
}

// DriverPortGrades returns the single grading table for diagnostics.
func DriverPortGrades() []PortGrade {
	out := make([]PortGrade, 0, len(driverPortGrades))
	for _, grade := range driverPortGrades {
		out = append(out, PortGrade{
			Name: grade.name, Unit: grade.unit,
			Critical: grade.level == driverPortCritical,
			Breaks:   grade.breaks,
		})
	}
	return out
}

// DriverPortIsSet reports whether the named graded port is wired.
func DriverPortIsSet(ports DriverPorts, name string) bool {
	for _, grade := range driverPortGrades {
		if grade.name == name {
			return grade.isSet(ports)
		}
	}
	return false
}

// driverPortGrades 是逐格分级表：顺序照按键链（会话 → 回合 → 板 → 子代理）。
var driverPortGrades = []driverPortGrade{
	{name: "catalog", unit: "sessionunit", level: driverPortCritical,
		breaks: "session.list 列会话/选会话", isSet: func(p DriverPorts) bool { return p.Catalog != nil }},
	{name: "reads", unit: "sessionunit", level: driverPortCritical,
		breaks: "session.snapshot/session.history 把对话画出来", isSet: func(p DriverPorts) bool { return p.Reads != nil }},
	{name: "eventreads", unit: "sessionunit", level: driverPortOptional,
		breaks: "session.events 缺口恢复退化为整份快照", isSet: func(p DriverPorts) bool { return p.EventReads != nil }},
	{name: "lifecycle", unit: "sessionunit", level: driverPortOptional,
		breaks: "session.create/resume/evict/pin 新建·唤醒·淘汰·置顶四个按键不出现",
		isSet:  func(p DriverPorts) bool { return p.Lifecycle != nil }},
	{name: "turns", unit: "turnunit", level: driverPortCritical,
		breaks: "turn.on/turn.off 发一句、停一轮", isSet: func(p DriverPorts) bool { return p.Turns != nil }},
	{name: "answers", unit: "turnunit", level: driverPortCritical,
		breaks: "interaction.answer 批一下待批项", isSet: func(p DriverPorts) bool { return p.Answers != nil }},
	{name: "orphans", unit: "turnunit", level: driverPortOptional,
		breaks: "orphan.list/dispose 无主审批卡面板退场（其余照常）",
		isSet:  func(p DriverPorts) bool { return p.Orphans != nil }},
	{name: "observations", unit: "boardunit", level: driverPortCritical,
		breaks: "observer.register/ack 推送面", isSet: func(p DriverPorts) bool { return p.Observations != nil }},
	{name: "residency", unit: "boardunit", level: driverPortOptional,
		breaks: "board.shutdown 整台机器收工（老板子没有这个口：收尾退回只断连接）",
		isSet:  func(p DriverPorts) bool { return p.Residency != nil }},
	{name: "subagents", unit: "subagentunit", level: driverPortOptional,
		breaks: "execution.subagent_list 子代理面板退场（面板自述未装配，其余照常）",
		isSet:  func(p DriverPorts) bool { return p.Subagents != nil }},
	{name: "goalactions", unit: "goalroute", level: driverPortOptional,
		breaks: "目标面板的暂停/继续按钮退场（其余照常）",
		isSet:  func(p DriverPorts) bool { return p.GoalActions != nil }},
	{name: "toolrecordactions", unit: "toolrecordunit", level: driverPortOptional,
		breaks: "工具记录面板退场（其余照常）",
		isSet:  func(p DriverPorts) bool { return p.ToolRecordActions != nil }},
	{name: "referenceactions", unit: "referenceunit", level: driverPortOptional,
		breaks: "工具结果正文引用无法读取",
		isSet:  func(p DriverPorts) bool { return p.ReferenceActions != nil }},
	{name: "rolesessionactions", unit: "roleunit", level: driverPortOptional,
		breaks: "角色会话快照无法读取",
		isSet:  func(p DriverPorts) bool { return p.RoleSessionActions != nil }},
	{name: "accountviewactions", unit: "accountunit", level: driverPortOptional,
		breaks: "账户列表、详情、选择和余额面板退场（账户写面仍未接）",
		isSet:  func(p DriverPorts) bool { return p.AccountViewActions != nil }},
	{name: "workspacereadactions", unit: "workspaceunit", level: driverPortOptional,
		breaks: "工作区树、文件与 Git 只读面板退场（工作区写面仍未接）",
		isSet:  func(p DriverPorts) bool { return p.WorkspaceReadActions != nil }},
	{name: "queue", unit: "conversationunit", level: driverPortOptional,
		breaks: "排队输入的重排与撤回退场",
		isSet:  func(p DriverPorts) bool { return p.Queue != nil }},
	{name: "messageedit", unit: "conversationunit", level: driverPortOptional,
		breaks: "编辑用户消息并原子分叉退场",
		isSet:  func(p DriverPorts) bool { return p.MessageEdit != nil }},
	{name: "conversation", unit: "conversationunit", level: driverPortOptional,
		breaks: "统一会话查看、聊天与恢复状态面板退场",
		isSet:  func(p DriverPorts) bool { return p.Conversation != nil }},
	{name: "historysearchactions", unit: "conversationunit", level: driverPortOptional,
		breaks: "压缩栈历史检索退场",
		isSet:  func(p DriverPorts) bool { return p.HistorySearchActions != nil }},
	{name: "switchactions", unit: "policyunit", level: driverPortOptional,
		breaks: "权限档位与 composer 旋钮退场",
		isSet:  func(p DriverPorts) bool { return p.SwitchActions != nil }},
	{name: "rolesettings", unit: "policyunit", level: driverPortOptional,
		breaks: "角色策略设置面板退场",
		isSet:  func(p DriverPorts) bool { return p.RoleSettings != nil }},
	{name: "workspacewriteactions", unit: "workspaceunit", level: driverPortOptional,
		breaks: "工作区创建、绑定、树与文件写退场",
		isSet:  func(p DriverPorts) bool { return p.WorkspaceWriteActions != nil }},
	{name: "mediaactions", unit: "mediaunit", level: driverPortOptional,
		breaks: "输入框图片附件退场",
		isSet:  func(p DriverPorts) bool { return p.MediaActions != nil }},
	{name: "workitemactions", unit: "workitemunit", level: driverPortOptional,
		breaks: "工作项与 teammate 检查面板退场",
		isSet:  func(p DriverPorts) bool { return p.WorkItemActions != nil }},
	{name: "scheduledtaskactions", unit: "scheduleunit", level: driverPortOptional,
		breaks: "定时任务面板退场",
		isSet:  func(p DriverPorts) bool { return p.ScheduledTaskActions != nil }},
	{name: "sessionsubmitter", unit: "turnunit", level: driverPortOptional,
		breaks: "指定会话提交与带图提交退场",
		isSet:  func(p DriverPorts) bool { return p.SessionSubmitter != nil }},
	{name: "accountactions", unit: "accountunit", level: driverPortOptional,
		breaks: "账户详情与写面退场",
		isSet:  func(p DriverPorts) bool { return p.AccountActions != nil }},
	{name: "sessionforker", unit: "sessionunit", level: driverPortOptional,
		breaks: "会话分叉按键退场", isSet: func(p DriverPorts) bool { return p.SessionForker != nil }},
	{name: "sessiondeleter", unit: "sessionunit", level: driverPortOptional,
		breaks: "会话删除按键退场", isSet: func(p DriverPorts) bool { return p.SessionDeleter != nil }},
	{name: "sessionarchiver", unit: "sessionunit", level: driverPortOptional,
		breaks: "会话归档按键退场", isSet: func(p DriverPorts) bool { return p.SessionArchiver != nil }},
	{name: "sessionmetawriter", unit: "sessionunit", level: driverPortOptional,
		breaks: "别名与排序位退场", isSet: func(p DriverPorts) bool { return p.SessionMetaWriter != nil }},
	{name: "dots", unit: "dotunit", level: driverPortOptional,
		breaks: "Dot 渠道路由 / Dot 管理面板退场（im 驱动的关键格由它自己的装配判据自证）",
		isSet:  func(p DriverPorts) bool { return p.Dots != nil }},
	{name: "dotactions", unit: "dotunit", level: driverPortOptional,
		breaks: "Dot 管理面板写面退场（列表只读，创建/绑定/启动不可用）",
		isSet:  func(p DriverPorts) bool { return p.DotActions != nil }},
	{name: "dotpointers", unit: "dotunit", level: driverPortOptional,
		breaks: "Dot 指针列表与客场地管辖动作退场（v29）",
		isSet:  func(p DriverPorts) bool { return p.DotPointers != nil }},
	{name: "promptoptimizer", unit: "dotunit", level: driverPortOptional,
		breaks: "M4 提示词优化卡无数据源（三处对比预览卡退场）",
		isSet:  func(p DriverPorts) bool { return p.PromptOptimizer != nil }},
	{name: "dottaskboard", unit: "dotunit", level: driverPortOptional,
		breaks: "dots 右栏任务 KV 看板与 Worker 跨态跳转退场（S19）",
		isSet:  func(p DriverPorts) bool { return p.DotTaskBoard != nil }},
	{name: "dotchatsessions", unit: "dotunit", level: driverPortOptional,
		breaks: "dots 群头栏的窗口/驻群成员数据退场（S19）",
		isSet:  func(p DriverPorts) bool { return p.DotChatSessions != nil }},
	{name: "telemetry", unit: "boardunit", level: driverPortOptional,
		breaks: "侧边状态栏外挂监控（Telemetry Sidecar）启停与状态查询退场",
		isSet:  func(p DriverPorts) bool { return p.Telemetry != nil }},
	{name: "toolcapabilities", unit: "boardunit", level: driverPortOptional,
		breaks: "工具族开关面板退场（工具面按板子默认档跑）",
		isSet:  func(p DriverPorts) bool { return p.ToolCapabilities != nil }},
	{name: "browserprojection", unit: "boardunit", level: driverPortOptional,
		breaks: "受控浏览器投影与人工接管面退场（browser.action 不可用）",
		isSet:  func(p DriverPorts) bool { return p.BrowserProjection != nil }},
}

// Critical 报告**关键端口**缺失（D7：关键模块失败 = 明确"不能运行"，不许静默降级）。
//
// 判据（plan §4 的表）：`Catalog` / `Reads` / `Turns` / `Answers` / `Observations`
// 是驱动的"能不能用"底线——缺任一条，这个前端连"看会话、发一句、批一下"都做不了。
// 调用方必须把它当成装配错误：报错原文点名缺什么、并指出该升哪个产物（产物与协议的
// 对应关系见 `boot/residency.go` 的兼容矩阵），不要"看起来跑起来了"。
//
// 措辞与 `Optional` 分开是这一格的全部意义：把两类混在一张清单里时，调用方只能
// 二选一——要么对边缘缺失也拒绝启动（过度），要么对关键缺失也继续跑（危险）。
// 每条都带"缺了做不到什么"，因为装配期的人看到的只有这一句。
func (p DriverPorts) Critical() (missing []string) {
	for _, grade := range driverPortGrades {
		if grade.level != driverPortCritical || grade.isSet(p) {
			continue
		}
		missing = append(missing, fmt.Sprintf("%s（%s：%s）", grade.name, grade.unit, grade.breaks))
	}
	return missing
}

// Optional 报告**边缘端口**缺失（D7：边缘模块失败 = 兜底顶着，但**必须上报原因**）。
//
// 四格都属边缘：`Lifecycle`（新建/唤醒/淘汰/置顶四个按键不出现，已开会话照常可读可聊）、
// `Orphans`（无主审批卡面板退场）、`Residency`（老板子没有 `board.shutdown`：收尾退回
// "只断连接"——P2 立的既有口径）、`Subagents`（子代理面板退场，自述"未装配：<原因>"）。
//
// 调用方拿到非空结果**不许静默**：界面一行 + stderr 一行，把原因说出来（C10）。
// 反过来也**不许**因为这几格缺失而拒绝启动（那是把边缘当关键）。
func (p DriverPorts) Optional() (missing []string) {
	for _, grade := range driverPortGrades {
		if grade.level != driverPortOptional || grade.isSet(p) {
			continue
		}
		missing = append(missing, fmt.Sprintf("%s（%s：%s）", grade.name, grade.unit, grade.breaks))
	}
	return missing
}

// DriverPortsFromClient 把一条握手完成的驱动连接折成各端口。
//
// 这是**唯一**的折端口入口；它只做字段搬运，不在各前端重复。
func DriverPortsFromClient(client *hubclient.Client) DriverPorts {
	if client == nil {
		return DriverPorts{}
	}
	return DriverPorts{
		Catalog:               client,
		Reads:                 client,
		EventReads:            client,
		Lifecycle:             client,
		Turns:                 client,
		Answers:               client,
		Orphans:               client,
		Observations:          client,
		Residency:             client,
		Subagents:             client,
		GoalActions:           client,
		ToolRecordActions:     client,
		ReferenceActions:      client,
		RoleSessionActions:    client,
		AccountViewActions:    client,
		WorkspaceReadActions:  client,
		Queue:                 client,
		MessageEdit:           client,
		Conversation:          client,
		HistorySearchActions:  client,
		SwitchActions:         client,
		RoleSettings:          client,
		WorkspaceWriteActions: client,
		MediaActions:          client,
		WorkItemActions:       client,
		ScheduledTaskActions:  client,
		SessionSubmitter:      client,
		AccountActions:        client,
		SessionForker:         client,
		SessionDeleter:        client,
		SessionArchiver:       client,
		SessionMetaWriter:     client,
		Dots:                  client,
		DotActions:            client,
		DotPointers:           client,
		PromptOptimizer:       client,
		DotTaskBoard:          client,
		DotChatSessions:       client,
		Telemetry:             client,
		ToolCapabilities:      client,
		BrowserProjection:     client,
	}
}

// 每一格都必须是**这个类型真交得出来的**：字段一旦加进来而线上实现不在，编译就红。
// 这几行是"不许恒 nil 装饰字段"（D17）在聚合体这一侧的机器判据——反向（线上实现
// 出现了但字段没加）由 `test/driver_ports_grade_test.go` 的台账门禁钉住。
var (
	_ port.Catalog                  = (*hubclient.Client)(nil)
	_ port.Reads                    = (*hubclient.Client)(nil)
	_ port.EventReads               = (*hubclient.Client)(nil)
	_ port.SessionLifecycle         = (*hubclient.Client)(nil)
	_ port.Turns                    = (*hubclient.Client)(nil)
	_ port.Answers                  = (*hubclient.Client)(nil)
	_ port.OrphanDisposals          = (*hubclient.Client)(nil)
	_ port.Observations             = (*hubclient.Client)(nil)
	_ port.Residency                = (*hubclient.Client)(nil)
	_ port.Subagents                = (*hubclient.Client)(nil)
	_ port.GoalActions              = (*hubclient.Client)(nil)
	_ port.ToolRecordActions        = (*hubclient.Client)(nil)
	_ port.ReferenceActions         = (*hubclient.Client)(nil)
	_ port.RoleSessionActions       = (*hubclient.Client)(nil)
	_ port.AccountViewActions       = (*hubclient.Client)(nil)
	_ port.WorkspaceReadActions     = (*hubclient.Client)(nil)
	_ port.Queue                    = (*hubclient.Client)(nil)
	_ port.MessageEdit              = (*hubclient.Client)(nil)
	_ port.ConversationSessions     = (*hubclient.Client)(nil)
	_ port.HistorySearchActions     = (*hubclient.Client)(nil)
	_ port.SwitchActions            = (*hubclient.Client)(nil)
	_ port.RoleSettings             = (*hubclient.Client)(nil)
	_ port.WorkspaceWriteActions    = (*hubclient.Client)(nil)
	_ port.MediaActions             = (*hubclient.Client)(nil)
	_ port.WorkItemActions          = (*hubclient.Client)(nil)
	_ port.ScheduledTaskActions     = (*hubclient.Client)(nil)
	_ port.SessionSubmitter         = (*hubclient.Client)(nil)
	_ port.AccountActions           = (*hubclient.Client)(nil)
	_ port.SessionForker            = (*hubclient.Client)(nil)
	_ port.SessionDeleter           = (*hubclient.Client)(nil)
	_ port.SessionArchiver          = (*hubclient.Client)(nil)
	_ port.SessionMetaWriter        = (*hubclient.Client)(nil)
	_ port.Dots                     = (*hubclient.Client)(nil)
	_ port.DotActions               = (*hubclient.Client)(nil)
	_ port.DotPointers              = (*hubclient.Client)(nil)
	_ port.PromptOptimizer          = (*hubclient.Client)(nil)
	_ port.DotTaskBoard             = (*hubclient.Client)(nil)
	_ port.DotChatSessions          = (*hubclient.Client)(nil)
	_ port.Telemetry                = (*hubclient.Client)(nil)
	_ port.ToolCapabilityActions    = (*hubclient.Client)(nil)
	_ port.BrowserProjectionActions = (*hubclient.Client)(nil)
)
