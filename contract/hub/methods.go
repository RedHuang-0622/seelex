package hub

// 方法名——**逐字**对应实施规格 §3 的四张表。协议里方法名是身份，不是文案：
// 改一个字母就是新增方法（而新增方法必须先升 ProtoVersion）。
//
// 未知方法一律显式拒绝（ErrUnknownMethod / LocalCodeUnknownMethod），
// 因为"静默成功"会让驱动把未执行的命令当成已执行。
const (
	// 驱动 → 板（命令面）
	MethodHello             = "hello"
	MethodTurnOn            = "turn.on"
	MethodTurnOff           = "turn.off"
	MethodInteractionAnswer = "interaction.answer"
	MethodSessionCreate     = "session.create"
	MethodSessionResume     = "session.resume"
	MethodSessionEvict      = "session.evict"
	MethodSessionPin        = "session.pin"
	MethodSessionUnpin      = "session.unpin"
	MethodSessionList       = "session.list"
	MethodObserverRegister  = "observer.register"
	MethodObserverAck       = "observer.ack"
	MethodObserverUnreg     = "observer.unregister"
	MethodBoardState        = "board.state"

	// 驱动 → 板：**整台机器收工**（v7 新增，P2 `residency-cascade`）。
	//
	// 为什么不能复用 `host.drain`：那是**逐宿主**、且由板发给宿主的命令；驱动没有
	// "板上有哪些宿主"的全集，也不该自己算出全集再逐个发。板级自退需要驱动能表达
	// 一句话："这台机器要收了"。回执**不等**收尾完成（否则驱动会卡在一条 RPC 上），
	// 收尾事实由推送面告知（`host.drained` 逐条 + 退出）。
	MethodBoardShutdown = "board.shutdown"

	// 驱动 → 板：只读面（v2 新增，见 read.go）。窗口口径 = limits.history_window，
	// 翻页必须含接缝行（相邻页重叠 ≥1 行），否则驱动没有行身份可钉视口。
	MethodSessionSnapshot = "session.snapshot"
	MethodSessionHistory  = "session.history"
	MethodSessionEvents   = "session.events"
	// 驱动 → 板：会话挂接（v23 新增，见 attach.go）。一次 RPC = 基线 + 水位 +
	// 补读页 + 宿主期号，取代"先关旧订阅 → 拉快照 → 再建新订阅"的三段式。
	MethodSessionAttach = "session.attach"
	MethodFrontendClose = "frontend.close"

	// 驱动 → 板：孤儿审批的人工处置（v4 新增，见 orphan.go）。
	//
	// 为什么必须是两个方法而不是一个"清理"命令：孤儿审批的两条路后果相反
	// （作废 / 重新挂上），合成一条就只能靠参数里的字符串区分——那正是
	// "人到底选了哪条"最容易丢失的地方。而且 list 与 dispose 分开，驱动才能
	// 先给人看清楚"判定依据"再让人点。
	MethodOrphanList    = "orphan.list"
	MethodOrphanDispose = "orphan.dispose"

	// 驱动 → 板：子代理列表读面（阶段 1 新增，见 subsession.go）。
	//
	// 名字取 `execution.*` 而不是 `session.*`：后者已专指会话本身
	// （session.list/snapshot/history/create/...），子代理读面不是会话读面
	// （docs/2026-11-09-subsession-dataflow §4.3 第 3 条）。纯读、幂等。
	MethodExecutionSubagentList = "execution.subagent_list"

	// 驱动 → 板：目标面板 pull 通道的暂停/继续写位（v9 新增）。
	// 只写续跑位，不打断当前回合、不立即发行；真实状态由下一个快照刷新。
	MethodGoalPause    = "goal.pause"
	MethodGoalContinue = "goal.continue"

	MethodToolRecordBoard = "tool_record.board"
	MethodReferenceResult = "reference.tool_result"
	MethodRoleSessionRead = "role_session.read"
	MethodAccountList     = "account.list"
	MethodAccountSelect   = "account.select"
	MethodAccountBalance  = "account.balance"
	MethodWorkspaceRead   = "workspace.read"
	MethodQueueReorder    = "queue.reorder"
	MethodQueueRecall     = "queue.recall"
	// MethodQueueCommit 是就绪队列**整批提交**（两段队列的第二段入口）。
	//
	// 形状见 contract/hub.QueueCommitParams（整批、保序、client_msg_id 幂等）；
	// 回执是 protocol.QueueCommitReceipt（接受 / 实际入队条数 / 幂等跳过条数）。
	// queue.reorder / queue.recall 是**已登记的废弃面**（旧编辑端口）：就绪队列
	// append-only，排序与撤回属于前端那一段（编辑队列）。
	MethodQueueCommit         = "queue.commit"
	MethodMessageEdit         = "session.edit_and_fork"
	MethodHistorySearch       = "history.search"
	MethodConversationView    = "conversation.view"
	MethodConversationChat    = "conversation.chat"
	MethodConversationRecover = "conversation.recover"
	MethodPolicyRead          = "policy.read"
	MethodPolicyWrite         = "policy.write"
	MethodPolicyChanged       = "policy.changed"
	MethodWorkspaceWrite      = "workspace.write"
	MethodMediaAttach         = "media.attach"
	MethodMediaResolve        = "media.resolve"
	MethodMediaRead           = "media.read"
	MethodWorkItemBoard       = "work_item.board"
	MethodWorkItemWrite       = "work_item.write"
	MethodScheduleList        = "schedule.list"
	MethodScheduleEdit        = "schedule.edit"
	MethodDotList             = "dot.list"
	MethodDotEdit             = "dot.edit"
	MethodDotSessionList      = "dot.session.list"
	MethodDotSessionContinue  = "dot.session.continue"
	MethodDotSessionEnd       = "dot.session.end"
	MethodDotSessionDelete    = "dot.session.delete"
	MethodDotShare            = "dot.share"
	MethodDotRevoke           = "dot.revoke"

	// 文档上传/读取（v31 候选，形状见 document.go）：复用图片分片的
	// upload_id/offset/finish 机制，但 DTO、上限与落盘种类独立。旧板子认不出
	// 这三个名字时必须显式回 UNKNOWN_METHOD，不得把文档当成图片收下。
	MethodMediaAttachDocument  = "media.attach_document"
	MethodMediaResolveDocument = "media.resolve_document"
	MethodMediaReadDocument    = "media.read_document"

	// 驱动 → 板：会话中心聊天面（v30 新增，形状见 dot.go 的 DotChat* 段）。
	//
	// 六个方法按"窄写读"分格而不是一个大 upsert：创建/邀请/传唤/离开/删除各自
	// 的管辖权与幂等语义不同（如 guest_cannot_delete、顺位继承），合成一个 op
	// 大口会让越权判据和幂等键互相打架。list 是唯一读格。M0 落契约形状，
	// handler 随 M1/M2 进入 hello.implemented。
	MethodDotChatList   = "dot.chat.list"
	MethodDotChatCreate = "dot.chat.create"
	MethodDotChatInvite = "dot.chat.invite"
	MethodDotChatSummon = "dot.chat.summon"
	MethodDotChatLeave  = "dot.chat.leave"
	MethodDotChatDelete = "dot.chat.delete"

	// 驱动 → 板：任务 KV 看板读面（v30 新增，裁决 8）。归属派活 Dot 本体——
	// 同 Dot 跨窗口共享直读；跨 Dot 直读在 handler 里结构性拒绝
	// （cannot_read_other_dot_tasks，M3 接线）。
	MethodDotDispatchList = "dot.dispatch.list"

	// 驱动 → 板：任务派发写面（v30 M3 新增，裁决 11/13/14，形状见 dot.go 的
	// DotDispatch* / DotCancelDispatch / DotResumeWorker 段）。派发即订阅（落盘
	// K→[]Workers 账本后 Worker 终态自动双路广播）；刹停与提权续跑只认派活
	// 管家本人；续跑必须携带经校验的真实人类确认锚点。
	MethodDotDispatchCreate = "dot.dispatch.create"
	MethodDotCancelDispatch = "dot.cancel.dispatch"
	MethodDotResumeWorker   = "dot.resume.worker"

	// 驱动 → 板：提示词优化服务（v30 新增，D11）。三处目标（dot_system /
	// subagent_role / user_composer）共用一个方法，目标词表在
	// contract/dto.PromptOptimizeTargetKind；M4 接线 application/promptopt。
	MethodPromptOptimize = "prompt.optimize"
	MethodAccountDetails = "account.details"
	MethodAccountUpsert  = "account.upsert"
	MethodAccountDelete  = "account.delete"
	MethodAccountWindow  = "account.window"
	MethodSessionFork    = "session.fork"
	MethodSessionDelete  = "session.delete"
	MethodSessionArchive = "session.archive"
	MethodSessionMeta    = "session.meta"

	// 驱动 → 板：会话内全量用户输入索引（v32 新增，形状见 read.go 的
	// SessionInputIndexParams；结果直接复用 contract/protocol.SessionInputIndex）。
	//
	// 这是对话区右侧导航刻度的数据源：索引**整会话**（含尚未翻出的早期轮次）。
	// 旧板子认不出这个名字时必须显式回 UNKNOWN_METHOD，不得回空索引冒充
	// "这个会话没有用户输入"。
	MethodSessionInputIndex = "session.input_index"

	// 驱动 → 板：外挂监控（Telemetry Sidecar）配置与状态读面。
	MethodTelemetryConfigure = "telemetry.configure"
	MethodTelemetryStatus    = "telemetry.status"

	// 驱动 → 板：工具族开关与受控浏览器控制面。
	MethodToolCapabilitiesGet = "runtime.tool_capabilities"
	MethodToolCapabilitiesSet = "runtime.tool_capabilities.set"
	MethodBrowserAction       = "browser.action"

	// 驱动/宿主 → 板：记忆系统 v2（方案 E+）异步收敛调度与输入框交互心跳（见 memory.go）。
	MethodMemoryEnqueue           = "memory.enqueue"
	MethodMemoryStatus            = "memory.status"
	MethodMemoryRollback          = "memory.rollback"
	MethodMemoryPause             = "memory.pause"
	MethodMemoryResume            = "memory.resume"
	MethodSessionComposerActivity = "session.composer_activity"

	// 板 → 驱动（推送面）
	MethodEvent        = "event"
	MethodSessionState = "session_state"
	MethodBoardEvent   = "board_event"
	MethodGap          = "gap"
	MethodReplay       = "replay"
	MethodSynced       = "synced"
	MethodError        = "error"

	// 宿主 → 板
	MethodHostRegister       = "host.register"
	MethodHostHeartbeat      = "host.heartbeat"
	MethodHostAppend         = "host.append"
	MethodHostEventPublish   = "host.event.publish"
	MethodHostApprovalOpen   = "host.approval.open"
	MethodHostApprovalClosed = "host.approval.closed"
	MethodHostSubsessionExit = "host.subsession.exited"

	MethodHostDrained    = "host.drained"
	MethodHostDeregister = "host.deregister"

	// 板 → 宿主
	MethodHostDeliver      = "host.deliver"
	MethodHostInterrupt    = "host.interrupt"
	MethodHostResolve      = "host.resolve"
	MethodHostDrain        = "host.drain"
	MethodHostKill         = "host.kill"
	MethodHostLeaseRevoked = "host.lease_revoked"

	// 板 → 宿主：单元调用隧道（v8 新增，见 invoke.go）。
	//
	// ⚠ 这一条承载的不是"一个动作"，而是**一整类动作**：板把某个 unit 方法名连同它自己的
	// 参数投给宿主，宿主按注册表认领并回执。为什么不做成 26 条独立方法：板与宿主是同机
	// 同产物的两个进程，不需要逐方法跨版本兼容；逐条新增只会让协议面与兼容矩阵一起膨胀
	// （决定与推理见 invoke.go 与 docs/.../w1-contract-census.md §11，决策号 D22）。
	//
	// 纪律：板只转自己方法表里有的方法；宿主只答自己注册过的方法；未注册一律
	// METHOD_NOT_IMPLEMENTED——隧道不等于"任意透传"。
	MethodHostInvoke = "host.invoke"
)

// MethodDirection 标识方法属于哪条方向。方向错了不是"兼容"，是错投。
type MethodDirection string

// 四个方向（§3 的四张表）。
const (
	DirectionDriverToBoard MethodDirection = "driver_to_board"
	DirectionBoardToDriver MethodDirection = "board_to_driver"
	DirectionHostToBoard   MethodDirection = "host_to_board"
	DirectionBoardToHost   MethodDirection = "board_to_host"
)

var (
	driverToBoardMethods = []string{
		MethodHello,
		MethodTurnOn,
		MethodTurnOff,
		MethodInteractionAnswer,
		MethodSessionCreate,
		MethodSessionResume,
		MethodSessionEvict,
		MethodSessionPin,
		MethodSessionUnpin,
		MethodSessionList,
		MethodObserverRegister,
		MethodObserverAck,
		MethodObserverUnreg,
		MethodBoardState,
		MethodBoardShutdown,
		MethodSessionSnapshot,
		MethodSessionHistory,
		MethodSessionEvents,
		MethodSessionAttach,
		MethodFrontendClose,
		MethodOrphanList,
		MethodOrphanDispose,
		MethodExecutionSubagentList,
		MethodGoalPause,
		MethodGoalContinue,
		MethodToolRecordBoard,
		MethodReferenceResult,
		MethodRoleSessionRead,
		MethodAccountList,
		MethodAccountSelect,
		MethodAccountBalance,
		MethodWorkspaceRead,
		MethodQueueReorder,
		MethodQueueRecall,
		MethodQueueCommit,
		MethodMessageEdit,
		MethodHistorySearch,
		MethodConversationView,
		MethodConversationChat,
		MethodConversationRecover,
		MethodPolicyRead,
		MethodPolicyWrite,
		MethodWorkspaceWrite,
		MethodMediaAttach,
		MethodMediaResolve,
		MethodMediaRead,
		MethodMediaAttachDocument,
		MethodMediaResolveDocument,
		MethodMediaReadDocument,
		MethodWorkItemBoard,
		MethodWorkItemWrite,
		MethodScheduleList,
		MethodScheduleEdit,
		MethodDotList,
		MethodDotEdit,
		MethodDotSessionList,
		MethodDotSessionContinue,
		MethodDotSessionEnd,
		MethodDotSessionDelete,
		MethodDotShare,
		MethodDotRevoke,
		MethodDotChatList,
		MethodDotChatCreate,
		MethodDotChatInvite,
		MethodDotChatSummon,
		MethodDotChatLeave,
		MethodDotChatDelete,
		MethodDotDispatchList,
		MethodDotDispatchCreate,
		MethodDotCancelDispatch,
		MethodDotResumeWorker,
		MethodPromptOptimize,
		MethodAccountDetails,
		MethodAccountUpsert,
		MethodAccountDelete,
		MethodAccountWindow,
		MethodSessionFork,
		MethodSessionDelete,
		MethodSessionArchive,
		MethodSessionMeta,
		MethodSessionInputIndex,
		MethodTelemetryConfigure,
		MethodTelemetryStatus,
		MethodToolCapabilitiesGet,
		MethodToolCapabilitiesSet,
		MethodBrowserAction,
		MethodTopologyEdgeUpsert,
		MethodTopologyEdgeRemove,
		MethodTopologyEgo,
		MethodTopologyNotify,
		MethodTopologyLogRead,
		MethodTopologyDomainUpsert,
		MethodTopologyDomainBreakthrough,
		MethodViewAttach,
		MethodViewDetach,
		MethodCursorAck,
		MethodMemoryEnqueue,
		MethodMemoryStatus,
		MethodMemoryRollback,
		MethodMemoryPause,
		MethodMemoryResume,
		MethodSessionComposerActivity,
	}

	boardToDriverMethods = []string{
		MethodEvent,
		MethodSessionState,
		MethodBoardEvent,
		MethodGap,
		MethodReplay,
		MethodSynced,
		MethodError,
		MethodPolicyChanged,
	}

	hostToBoardMethods = []string{
		MethodHostRegister,
		MethodHostHeartbeat,
		MethodHostAppend,
		MethodHostEventPublish,
		MethodHostApprovalOpen,
		MethodHostApprovalClosed,
		MethodHostSubsessionExit,
		MethodHostDrained,
		MethodHostDeregister,
	}

	boardToHostMethods = []string{
		MethodHostDeliver,
		MethodHostInterrupt,
		MethodHostResolve,
		MethodHostDrain,
		MethodHostKill,
		MethodHostLeaseRevoked,
		MethodHostInvoke,
	}

	methodDirectionIndex = buildMethodDirectionIndex()
)

func buildMethodDirectionIndex() map[string]MethodDirection {
	total := len(driverToBoardMethods) + len(boardToDriverMethods) + len(hostToBoardMethods) + len(boardToHostMethods)
	index := make(map[string]MethodDirection, total)
	for _, m := range driverToBoardMethods {
		index[m] = DirectionDriverToBoard
	}
	for _, m := range boardToDriverMethods {
		index[m] = DirectionBoardToDriver
	}
	for _, m := range hostToBoardMethods {
		index[m] = DirectionHostToBoard
	}
	for _, m := range boardToHostMethods {
		index[m] = DirectionBoardToHost
	}
	return index
}

// DriverToBoardMethods 返回驱动 → 板的全部方法（§3 表二）。
func DriverToBoardMethods() []string {
	return append([]string(nil), driverToBoardMethods...)
}

// BoardToDriverMethods 返回板 → 驱动的全部推送方法（§3 表二右列）。
func BoardToDriverMethods() []string {
	return append([]string(nil), boardToDriverMethods...)
}

// HostToBoardMethods 返回宿主 → 板的全部方法（§3 表三）。
func HostToBoardMethods() []string {
	return append([]string(nil), hostToBoardMethods...)
}

// BoardToHostMethods 返回板 → 宿主的全部方法（§3 表四）。
func BoardToHostMethods() []string {
	return append([]string(nil), boardToHostMethods...)
}

// MethodsByDirection 返回某个方向的全部方法；未知方向返回 nil。
func MethodsByDirection(direction MethodDirection) []string {
	switch direction {
	case DirectionDriverToBoard:
		return DriverToBoardMethods()
	case DirectionBoardToDriver:
		return BoardToDriverMethods()
	case DirectionHostToBoard:
		return HostToBoardMethods()
	case DirectionBoardToHost:
		return BoardToHostMethods()
	default:
		return nil
	}
}

// MethodDirectionOf 查方法所属方向；未知方法返回 false（调用方必须显式拒绝）。
func MethodDirectionOf(method string) (MethodDirection, bool) {
	direction, ok := methodDirectionIndex[method]
	return direction, ok
}

// IsKnownMethod 判断方法名是否在契约方法表内。
func IsKnownMethod(method string) bool {
	_, ok := methodDirectionIndex[method]
	return ok
}
