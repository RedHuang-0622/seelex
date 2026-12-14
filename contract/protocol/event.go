package model

import "encoding/json"

// event.go —— 事件信封的权威 wire 契约（包声明名是 model；见 state.go 头注）（M4，docs/2026-11-10-gui-slimming/plan.md）。
//
// 原件在 kernel/event（hub.go）：GUI 事件流只需要这些纯 wire 类型，不需要 Hub
// 实现。M4 起权威归属在这里，kernel/event 对同身份类型做别名（类型身份与 JSON
// 逐字不变，见 test/gui_contract_wire_test.go 的 golden）。
//
// Hub、订阅、kind 分类判据等有状态行为仍归 kernel/event。

// EventKind 是事件种类词（wire 上的 kind 字段）。
type EventKind string

const (
	EventSnapshotChanged       EventKind = "snapshot.changed"
	EventMessageAdded          EventKind = "message.added"
	EventMessageDelta          EventKind = "message.delta"
	EventToolStarted           EventKind = "tool.started"
	EventToolCompleted         EventKind = "tool.completed"
	EventSubagentChanged       EventKind = "subagent.changed"
	EventSubagentToolStarted   EventKind = "subagent.tool.started"
	EventSubagentToolCompleted EventKind = "subagent.tool.completed"
	EventRuntimeChanged        EventKind = "runtime.changed"
	// EventChatChanged 下发会话权威聊天运行态（ChatState 载荷）：运行/排队是
	// 后端口径，客户端不得从"收到增量事件"反推。
	EventChatChanged       EventKind = "chat.changed"
	EventBoardChanged      EventKind = "board.changed"
	EventTaskChanged       EventKind = "task.changed"
	EventInteractionOpened EventKind = "interaction.opened"
	EventInteractionClosed EventKind = "interaction.closed"
	EventError             EventKind = "error"
	EventResyncRequired    EventKind = "resync.required"
	EventExitRequested     EventKind = "app.exit_requested"
	// EventTeamChanged 通告"会话团队事实变了"（装配/工作顺序/入职/编辑成员）。
	// 载荷为空：团队面板的数据不在会话快照里（TUI 与 GUI 都按 RPC 拉取
	// AgentTeamView），这条事件只作废客户端的**面板缓存**，不改变快照——因此
	// 发布端用 revision=0（同 chat.changed 口径），否则"快照比事件新"的陈旧
	// 判据会把它丢掉，而面板缓存并不随快照翻转。
	EventTeamChanged EventKind = "team.changed"
	// EventTeammateToolStarted / EventTeammateToolCompleted 通告"某个 teammate 在它
	// 自己的角色会话里刚发起 / 收口了一次工具调用"（载荷 = dto.RoleToolActivity）。
	//
	// 它们是 subagent.tool.* 的**员工侧对称面**：子代理那条按 NodeID 落进 Plan 节点的
	// 有界 tool_events（详情有权威投影可读）；员工这条**不落快照**——员工的权威记录在
	// 角色会话里（AgentTeamRoleSnapshot 是读面），这里只送"它刚动了"这一件事。因此
	// 与 team.changed 同口径用 revision=0：载荷不进快照，带 revision 会被"快照比事件新"
	// 的陈旧判据吃掉，逐帧的进度就又退化成"等这一轮跑完才看得到"。
	EventTeammateToolStarted   EventKind = "teammate.tool.started"
	EventTeammateToolCompleted EventKind = "teammate.tool.completed"
	// EventCompactionProgress 通告"一轮上下文压缩正在逐关收口"（判据估算→装配
	// →替换 provider 历史→渲染帧→存帧→写记录），前端进度条据此推进。载荷不进
	// 快照（压缩记录本身才进），因此与 team.changed 同口径用 revision=0：否则
	// "快照比事件新"的陈旧判据会把中途的进度帧吃掉。终局（done/failed）后本轮
	// 进度生命周期即结束。
	EventCompactionProgress EventKind = "compaction.progress"
	// EventViewSessionChanged 通告权威视图会话已被应用在内部切换（进程级、
	// 空 sid，投递给所有订阅者）：运行中冷恢复失败把视图回退到切换前会话 /
	// 草稿时，GUI Bridge 的事件订阅键仍钉在失败目标会话上，其订阅已永远
	// 沉默——渲染层停在 restoring 空壳（输入框禁用）。订阅者收到本事件应
	// 把订阅对齐到当前权威视图会话并重建，而不是把它当普通事件渲染。
	EventViewSessionChanged EventKind = "view.session.changed"
	// EventSessionsChanged 通告"某个会话的可见状态变了"（进程级、空 sid）：
	// 状态 owner 是会话单元，显示面（会话目录 / 后台运行态）不是 owner。
	// 当前视图会话有自己的 snapshot.changed；**后台会话**没有视图订阅，因此
	// 由这条进程级事件通知所有订阅者重拉权威快照，目录行按单元重新富化。
	EventSessionsChanged EventKind = "sessions.changed"
	// EventBoardEvent 是板级事实（@board 保留流）的前端事件形状：payload 为
	// {kind:"deleted"|"evicted"|"resumed", session_id, ...}。kind 词表随板级
	// 事件逐个补。
	EventBoardEvent EventKind = "board.event"
	// EventBrowserProjection 推送受控浏览器的瞬态画面与 Agent 虚拟光标（revision=0，
	// 不落会话持久化历史，载荷为 dto.BrowserProjectionFrame）。
	EventBrowserProjection EventKind = "browser.projection"
	// EventToolCapabilitiesChanged 通告进程级工具族开关（computer_use / browser_use）已变更。
	EventToolCapabilitiesChanged EventKind = "tool.capabilities.changed"
)

// Event 是事件信封（wire 形状冻结，golden 钉着字节级 JSON）。
type Event struct {
	ProtocolVersion int    `json:"protocol_version"`
	Seq             uint64 `json:"seq"`
	// DeliverySeq 是订阅内的投递序号（从 1 起，由 Hub 在投递端赋值）：会话级
	// 订阅在投递端过滤掉其它会话的事件，全局 Seq 必然跳号，因此客户端判定
	// "是否丢了事件"只能看 DeliverySeq —— 缓冲溢出的 ResyncRequired 是唯一
	// 的丢失信号。发布方拿到的返回值不携带该字段。
	DeliverySeq uint64 `json:"delivery_seq,omitempty"`
	Revision    uint64 `json:"revision"`
	RequestID   string `json:"request_id,omitempty"`
	// SessionID 是事件所属会话的路由键（M1 起 chat 生命周期事件携带；
	// 空值表示全局事件，SubscribeSession 不过滤）。
	SessionID string          `json:"session_id,omitempty"`
	Kind      EventKind       `json:"kind"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

// ReplayResult 是重放窗口的回执：Events 按序排列，Covered=false 表示窗口没盖住
// sinceSeq 之后的全部序号，调用方必须整份重拉快照。
type ReplayResult struct {
	// Events 是窗口内 delivery_seq > sinceSeq 的事件，按序排列。
	Events []Event `json:"events"`
	// Covered 表示窗口覆盖了 sinceSeq 之后的全部序号；false 表示有事件已被淘
	// 汰（或该订阅未开重放窗口），调用方必须整份重拉快照。
	Covered bool `json:"covered"`
}
