package gui

// dependencies.go — GUI 自己的装配面（**声明已经搬走**，W1 lift & shift）。
//
// 历史与现状：这 35 个接口原本声明在这里，理由是"一个端口的形状必须与某个 owner
// 的方法逐字一致，装配处才能直接把组件指针交出来"。那条理由仍然成立，但**它不构成
// 把声明留在前端包里的理由**——跨进程契约要用同一批签名，而 `driver/port` 的依赖面
// （标准库 + `contract/*`）比这里窄得多（这里曾经 import `application/*` 与
// `middle/protocol/model`，那是整张引擎依赖图的入口）。
//
// 所以现在的关系是：**声明在 `driver/port`，绑定在 `boot` 的装配表**，本文件只做两件事——
//
//  1. 把这批接口按 GUI 的既有名字**再导出**（`type Accounts = port.Accounts`）：桥面
//     （`bridge.go`）与 Wails 方法层的类型名一个字节都不用改，改名/搬家的成本吸收在
//     类型别名这一行里；
//  2. 声明 `Dependencies` 这一张装配表（字段 ← 组件指针的赋值语句就是编译期结构断言）。
//
// **只有一处例外**：`ViewEvents` 留在本文件（见它的注释）——三条 `Subscribe*` 返回的是
// `event.Subscription`（`kernel/event` 的活对象：channel + 三个闭包），而 `driver/port`
// 不许 import `kernel`（`test/driver_imports_test.go` 的传递闭包门禁）。它要等到接上
// 板侧 `observer.register/ack` 通道才能真正过界（= WORK-PLAN W2，唯一"改造而非搬运"的契约）。
//
// 搬家的逐方法台账（105 行：ctx / error / owner / unit / DTO 真身）见
// `docs/2026-11-09-residency-and-startup/w1-contract-census.md`。

import (
	"context"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// ── 号池 / 策略 / 目标（声明在 driver/port，见各文件）────────────────────────

// Accounts 是账号管理面（owner：`application/admin` 的 AccountApplication）。
type Accounts = port.Accounts

// Switches 是策略旋钮（owner：`application/policy` 的 SwitchApplication）。
type Switches = port.Switches

// Goals 是目标面板 ⏸/⟳ 的写面（owner：`application/goal`）。
type Goals = port.Goals

// RoleSettings 是"设置 → 角色设置"的读写面（owner：`application/policy` 的 RoleApplication）。
type RoleSettings = port.RoleSettings

// ── 视图与会话（sessionunit）─────────────────────────────────────────────────

// ViewSnapshot 是当前视图会话的快照读数（owner：`application/session/viewstate`）。
type ViewSnapshot = port.ViewSnapshot

// SessionCatalog 是会话目录/记录读面与目录收敛等待（owner：`application/session/query`）。
type SessionCatalog = port.SessionCatalog

// DraftStarter 进入新草稿会话（owner：`application/session` 的 DraftEntryApplication）。
type DraftStarter = port.DraftStarter

// SessionResumer 把视图切到某个已存在会话（owner：`application/session` 的 ResumeApplication）。
type SessionResumer = port.SessionResumer

// SessionForker 从父会话最新完整轮次分叉（owner：`application/session` 的 ForkApplication）。
type SessionForker = port.SessionForker

// SessionDeleter 删除一条会话记录并释放驻留资源（owner：`application/session` 的 DeleteApplication）。
type SessionDeleter = port.SessionDeleter

// SessionArchiver 归档一条会话（owner：`application/session` 的 ArchiveApplication）。
type SessionArchiver = port.SessionArchiver

// SessionMetaWriter 写会话展示元数据（owner：`application/session` 的 MetaApplication）。
type SessionMetaWriter = port.SessionMetaWriter

// ── 回合与内容（turnunit / conversationunit）───────────────────────────────

// SessionSubmitter 向**指定**会话提交输入（owner：`application/session` 的 SubmitApplication）。
type SessionSubmitter = port.SessionSubmitter

// SessionReceiptSubmitter is the receipt-preserving extension of the session
// submit port. Older submit-only owners remain supported by Bridge.
type SessionReceiptSubmitter interface {
	SubmitToSessionWithImagesReceipt(
		ctx context.Context,
		sessionID, text string,
		images []dto.ComposerImage,
		clientMsgID string,
	) (dto.ChatReceipt, error)
}

// TurnControl 是回合与进程级活动面（owner：`application/lifecycle`）。
type TurnControl = port.TurnControl

// InteractionResolver 裁决一条待决交互（owner：`application/session` 的 InteractionApplication）。
type InteractionResolver = port.InteractionResolver

// MessageEdit 是「编辑用户消息并自动分叉」的原子能力面（owner：`application/conversation/edit`）。
type MessageEdit = port.MessageEdit

// Queue 是排队输入的编辑面（owner：`application/conversation` 的 QueueApplication）。
type Queue = port.Queue

// ConversationSessions 是统一主/子代理会话读写面（owner：`application/conversation.UnifiedApplication`）。
type ConversationSessions = port.ConversationSessions

// HistorySearch 是压缩栈索引的历史检索面（owner：`application/conversation/search`）。
type HistorySearch = port.HistorySearch

// History 是会话历史的翻页读面（owner：`application/history`）。
type History = port.History

// ── 工作区 / 媒体 / 台账 / 工作项（各 unit）─────────────────────────────────

// WorkspaceCatalog 是项目环境与工作区查询面（owner：`application/workspace`）。
type WorkspaceCatalog = port.WorkspaceCatalog

// WorkspaceActions 是工作区绑定、树与文件写面（owner：`application/workspace/switch`）。
type WorkspaceActions = port.WorkspaceActions

// ComposerMedia 是输入框图片附件面（owner：`backend/tool/io/media` 的 SessionMedia）。
type ComposerMedia = port.ComposerMedia

// ScheduledTasks 是定时任务增改删面（owner：`application/admin/scheduler`）。
type ScheduledTasks = port.ScheduledTasks

// DotActionsPort 是 Dot 显式写面的本地别名（与 Schedules 同款：GUI 只做再导出）。
type DotActionsPort = port.DotActions

// DotPointersPort 是 Dot 任务会话指针与管辖权面的本地别名（v29）。
type DotPointersPort = port.DotPointers

// PromptOptimizerPort 是提示词优化面的本地别名（v30 M4/D11）：板 prompt.optimize
// RPC 隧道到活宿主（application/promptopt 判据在宿主进程执行）。
type PromptOptimizerPort = port.PromptOptimizer

// TelemetryPort 是外挂监控（Telemetry Sidecar）控制与状态读面的本地别名。
type TelemetryPort = port.Telemetry

// DotTaskBoardPort / DotChatSessionsPort 是 Dot 面板两条只读数据面的本地别名
// （v30 M4/S19）：任务 KV 看板（dot.dispatch.list）与聊天窗口列表（dot.chat.list）。
type DotTaskBoardPort = port.DotTaskBoard
type DotChatSessionsPort = port.DotChatSessions

// WorkItems 是工作项、teammate 与会话实时投影面（owner：`application/execution`）。
type WorkItems = port.WorkItems

// Subagents 是子代理**详情与清理**面（owner：`application/execution` 的 SubagentApplication）。
//
// 名字变更（W1）：`driver/port` 里 `Subagents` 这个名字已经被**线上读面**
// （`execution.subagent_list`）占用，所以详情/清理这一面在那边叫 `port.SubagentInspector`。
// GUI 侧保留既有名字 `Subagents` 以最小化改动面；方法集与签名一字未变。
// v25 起 `Detail` 的线上通道是窄面 `SubagentDetail`（见下）——本格在 split 形态下
// 退为"ClearTree 未接线的兜底 + mono 测试回退"，不再是详情的落点。
type Subagents = port.SubagentInspector

// RoleSessionReader 是角色会话只读观察面（owner：装配后的 `contract.RoleSessionsPort`）。
type RoleSessionReader = port.RoleSessionReader

// ToolRecords 是工具台账看板与开关面（owner：`application/execution/toolrecord`）。
type ToolRecords = port.ToolRecords

// References 是工具结果引用读面（owner：`application/reference`）。
type References = port.References

// ── 不过界的四格（LOCAL：形状与声明都在 driver/port，但板侧永远不实现）────

// Completion 是 composer 输入补全面（owner：`application/input`）。
type Completion = port.Completion

// Submitter 把一条输入提交给当前视图会话（owner：`application/input` 的 SubmissionApplication）。
type Submitter = port.Submitter

// Prompts 是 prompt 前缀层读数（owner：`application/prompt` 的 PromptStack）。
type Prompts = port.Prompts

// PerfReader 是进程性能读数（owner：`application/observability`）。
type PerfReader = port.PerfReader

// ViewLeasePort 是 UI 节点按需观察租约的消费方窄端口（view.attach / view.detach / cursor.ack）。
// 结构上满足 contract/port.ViewLeaseManager（如 *application/hub.ViewLeaseManager），
// 声明留在 gui 消费方以保持 ./gui 生产闭包仅含契约层与 driver 窄面。
type ViewLeasePort interface {
	Attach(observerID, targetNodeID string, ttl time.Duration) dto.ViewLease
	Renew(observerID, targetNodeID string, appliedSeq uint64, ttl time.Duration) (dto.ViewLease, bool)
	Detach(observerID, targetNodeID string)
	IsActive(observerID, targetNodeID string) bool
	SweepExpired(now time.Time) []dto.ViewLease
}

// AgentProfileCatalogPort 是子代理 Role 目录的消费方窄端口（出厂 agents/ + <dataRoot>/agents/）。
// 结构上满足 contract/port.AgentProfileCatalog（如 *backend/engine/agentprofile.Registry）。
type AgentProfileCatalogPort interface {
	List() []dto.AgentProfile
	Save(profile dto.AgentProfile) (dto.AgentProfile, error)
	Delete(id string) error
}

// MemoryConsolidationPort 是异步记忆收敛（Memory v2）配置的消费方窄端口。
// 具体读写 runtime-limits.json 覆盖层与内存 active limits 的实现由组合根注入，
// 保持 ./gui 生产闭包不直接依赖 backend/limit/overlay 或 kernel/limit。
type MemoryConsolidationPort interface {
	MemoryConsolidationSettings(dataRoot string) (dto.MemoryConsolidationConfig, error)
	SetMemoryConsolidationEnabled(dataRoot string, enabled bool) (dto.MemoryConsolidationConfig, error)
}

// ComposerActivityPort 是输入框活跃心跳的消费方窄端口（15s 节流上报，供 Memory v2 空闲收敛推迟）。
type ComposerActivityPort interface {
	NotifyComposerActivity(ctx context.Context, sessionID string) error
}

// Dependencies 是 GUI 从这里取应用能力的装配面：一个字段一个 owner 端口。
//
// 绑定语句（`boot/frontend_gui.go` 的字段 ← `assembly.Components` 的具体组件指针）
// 就是编译期结构断言，因此 gui 包内既没有适配器类型，也不需要额外的统一接口断言来钉住真机。
type Dependencies struct {
	// Accounts：S1 账号管理面。
	Accounts Accounts
	// Switches：权限档位（S1）+ composer 旋钮（S2）。
	Switches Switches
	// Goals：目标面板 ⏸/⟳ 写面（pull 通道，只写位/清位）。
	Goals Goals
	// RoleSettings：S2 角色设置读写面。
	RoleSettings RoleSettings
	// Completion：S2 输入补全。
	Completion Completion
	// History：S2 历史翻页。
	History History
	// ViewSnapshot：S3 视图快照读数。
	ViewSnapshot ViewSnapshot
	// EventReads is the durable gap-recovery reader (`session.events`).
	EventReads port.EventReads
	// Reads 是会话一屏快照读面（v26：Dot 管理面板的看板展开用它读 master 的
	// View 投影；会话对话区走的是 DriverView 内部那一份，这里是面板用的直读口）。
	Reads port.Reads
	// ViewEvents：S3 视图事件订阅（全量 / 按会话 / 带重放窗口）。
	// Observations 是板侧观察者帧通道（`observer.register/ack`，W2）。构造期就
	// 拒绝 nil（bridge.go）——mono 的进程内回退已随 mono 前端形态退役（2026-11-08）删除，
	// 帧通道是 GUI 事件的唯一来源。
	Observations port.Observations

	// SessionCatalog：S4 会话目录/记录读面与目录收敛等待。
	SessionCatalog SessionCatalog
	// Draft：S4 新草稿入口。
	Draft DraftStarter
	// Resume：S4 视图切到已存在会话。
	Resume SessionResumer
	// Fork：S4 从父会话最新轮次分叉。
	Fork SessionForker
	// Delete：S4 删除会话记录。
	Delete SessionDeleter
	// Archive：S4 归档会话。
	Archive SessionArchiver
	// Meta：S4 会话展示元数据。
	Meta SessionMetaWriter
	// SessionSubmit：S4 向指定会话提交输入。
	SessionSubmit SessionSubmitter
	// Submission：S4 向当前视图会话提交输入。
	Submission Submitter
	// Turn：S4 回合/进程级活动面（停机闸门、空闲等待、取消）。
	Turn TurnControl
	// Interaction：S4 待决交互裁决。
	Interaction InteractionResolver
	// Prompts：S4 prompt 前缀层读数。
	Prompts Prompts
	// Perf：S4 进程性能读数。
	Perf PerfReader
	// MessageEdit：S4 编辑用户消息并原子分叉。
	MessageEdit MessageEdit
	// Queue：S4 排队输入编辑。
	Queue Queue
	// Conversation：统一主/子代理会话读写。
	Conversation ConversationSessions
	// HistorySearch：压缩栈索引历史检索。
	HistorySearch HistorySearch
	// References：工具结果引用读面。
	References References
	// WorkspaceCatalog：项目环境、git 与批量项目查询。
	WorkspaceCatalog WorkspaceCatalog
	// WorkspaceActions：工作区绑定、树与文件写面。
	WorkspaceActions WorkspaceActions
	// Composer：输入框图片附件（落会话媒体分区 + 原图位置）。
	Composer ComposerMedia
	// Schedules：定时任务增改删。
	Schedules ScheduledTasks
	// Dots：Dot 注册表读面（v26 Dot 管理面板；数据根级实体，无会话门）。
	Dots port.Dots
	// PromptOptimizer：提示词优化面（v30 M4/D11；三处对比预览卡的数据源）。
	PromptOptimizer PromptOptimizerPort
	// Telemetry：外挂监控（Telemetry Sidecar）启停配置与状态查询面。
	Telemetry TelemetryPort
	// DotTaskBoard：Dot 任务 KV 看板读面（v30 M4/S19；dots 右栏看板与 Worker 跳转）。
	DotTaskBoard DotTaskBoardPort
	// DotChatSessions：Dot 聊天窗口列表（v30 M4/S19；群头栏驻群成员与窗口切换）。
	DotChatSessions DotChatSessionsPort
	// DotActions：Dot 显式写面（v26；create/delete/bind/unbind/start/stop）。
	DotActions DotActionsPort
	// DotPointers：Dot 指针列表与管辖权动作面（v29；dot.session.* / dot.share / dot.revoke）。
	DotPointers DotPointersPort
	// WorkItems：工作项、teammate 与会话实时投影。
	WorkItems WorkItems
	// Subagents：子代理详情与清理（线上列表面是 `port.Subagents`，不是这一格）。
	// v25 起 split 的详情读走下一格；本格只剩 ClearTree（split 下显式未接线）
	// 与 mono 测试回退。
	Subagents Subagents
	// RoleSessions：角色会话只读观察。
	RoleSessions RoleSessionReader
	// ToolRecords：工具台账看板与开关。
	ToolRecords ToolRecords
	// ToolCapabilities：进程级工具族开关（computer_use / browser_use，经 hub 读/写数据根覆盖层）。
	ToolCapabilities port.ToolCapabilityActions
	// BrowserProjection：受控浏览器投影、直接键鼠输入与人工接管端口（经 hub 转发）。
	BrowserProjection port.BrowserProjectionActions
	// Residency 是"整台机器收工"的口（v7 `board.shutdown`）。nil = 没有板子
	// （split 板子没起）：退出只断连接，不级联。
	//
	// 它是**唯一**从驱动面接进 GUI 的端口（P2 只接这一格）：窗口内其它面仍走本地
	// owner，逐面迁移是后续工作。接这一格不为渲染，只为"托盘退出 = 唯一真退出"。
	Residency port.Residency
	// ViewLeases 是 UI 节点按需观察租约管理面（view.attach / view.detach / cursor.ack）。
	// nil 时 Bridge 自动使用进程内本地 ViewLease 兜底，不阻塞前端按需订阅联调。
	ViewLeases ViewLeasePort
	// AgentProfiles 是子代理 Role 目录单一事实源端口（出厂 agents/ + <dataRoot>/agents/ 读写）。
	AgentProfiles AgentProfileCatalogPort
	// MemoryConsolidation 是异步记忆收敛（Memory v2）配置读写端口（由组合根注入）。
	MemoryConsolidation MemoryConsolidationPort
	// ComposerActivity 是输入框活跃心跳上报端口（可选；nil 时 Bridge.NotifyComposerActivity 安全 no-op）。
	ComposerActivity ComposerActivityPort
}
