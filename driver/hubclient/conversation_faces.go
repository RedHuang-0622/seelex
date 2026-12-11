package hubclient

// conversation_faces.go —— conversationunit 五组面的三处对照台账（wi-m3-conversation）。
//
// 与 `mono_only.go` 同一把尺，但问的问题更细：那一份只记"线上一条方法都没有"的面；
// conversation 这五组的**状态不一样**，所以台账必须先承认自己属于哪一类，再逐格给证据：
//
//	| 面 | 端口声明 | 板侧 handler | 线上方法 | 本包实现 | 结论 |
//	|---|---|---|---|---|---|
//	| `History`(2) | `driver/port/conversation.go` | `handleSessionHistory` | `session.history`（v2） | 由 `port.Reads` 承担（本包实现 `Reads`，**不**实现 `port.History`） | 数据面**已上线**，端口本形（视图会话）不过界 |
//	| `MessageEdit`(1) | 同上 | `handleMessageEdit` | `session.edit_and_fork` | 实现本接口 | 已上线 |
//	| `Queue`(3) | 同上 | `handleQueueReorder/Recall/Commit` | `queue.{reorder,recall,commit}` | 实现本接口 | 已上线 |
//	| `ConversationSessions`(3) | 同上 | `handleConversation*` | `conversation.{view,chat,recover}` | 实现本接口 | 已上线 |
//	| `HistorySearch`(1) | 同上 | `handleHistorySearch` | `history.search` | 由 `HistorySearchActions` 绑定当前会话 | 已上线 |
//
// 第一行**不许**读成"History 搬完了"。`session.history` 的线上形状是「显式 sessionID +
// before_seq 翻页」（`port.Reads.History`），而 `port.History` 的两条方法作用在**当前视图
// 会话**上——视图会话是前端本地状态（与 plan §1 #17 拒搬 `Submitter` 同一条判据），
// 所以它的跨进程形态只能是 `Reads`。两者不是同一个接口的两种方言，而是"两件事共用一次读"。
//
// 口径（C3）：本批**不新增协议方法**，也**不摆空壳**。空壳的害处不是"没用"，而是让驱动
// 以为这一面接上了，而事实是每次调用都失败、且失败点离真因很远。
//
// 这份台账什么时候该删：五组的 `Planned` 全部进 `contract/hub` 的那一天。第一个信号是
// `test/driver_conversation_faces_test.go` 变红——**先接线（端口实现 + `boot.DriverPorts`
// 字段 + 关键/边缘定性 + 升 ProtoVersion），再删本文件**；顺序反过来会造出"台账说没接、
// 线上已经接了"的第三种状态。

import "github.com/RedHuang-0622/seelex/driver/port"

// ConversationFaceState 是这一面今天在线上**属于哪一类**（不是"进度百分比"）。
type ConversationFaceState string

const (
	// FaceServedByCarrier：端口本形不过界，但这一面的数据由另一个已上线的端口方法承载。
	// 判据要求：Online 里的每条方法在契约、板侧 hello.implemented、客户端实现三处同时为真。
	FaceServedByCarrier ConversationFaceState = "served_by_carrier"
	// FaceMonoOnly：线上没有任何方法，端口只是 mono 形态的声明。
	// 判据要求：Planned 里的每条方法在契约、板侧、客户端三处**都找不到**。
	FaceMonoOnly ConversationFaceState = "mono_only"
)

// ConversationFace 是 conversationunit 的一格。
type ConversationFace struct {
	// Iface 是该接口的 typed nil 指针（`(*port.Queue)(nil)`）：只用来取 reflect 类型。
	// 本包**没有**任何一个类型实现这些接口——判据把这条事实当判据用（不摆空壳）。
	Iface any
	// Name 与 `driver/port` 里的类型名逐字一致（判据按它报错）。
	Name string
	// Owner 是唯一 owner 包：判据长在那里，不是它搬到板上的位置。
	Owner string
	// Unit 是板侧 unit（`board-migration-plan.md` §2.1 的映射表）。
	Unit string
	// PortMethods 是端口的方法数。判据拿 reflect 与接口真实的 `NumMethod()` 对账：
	// 接口加了方法而台账没跟，"这一面要过界多少"就会静默变化。
	PortMethods int
	// State 见 ConversationFaceState。
	State ConversationFaceState
	// Carrier 是承担跨进程形态的端口接口（typed nil），只有 FaceServedByCarrier 时非 nil。
	Carrier any
	// Online 是这一面今天在契约里**已有**的线上方法名（`contract/hub` 的常量值）。
	Online []string
	// Planned 是 plan 留给这一面、今天**不存在**的方法名。判据拿它们分别撞契约、客户端
	// 与板子，证明"线上没有"而不是"没人试过"。
	Planned []string
}

// ConversationFaces 返回 conversationunit 五组的台账。
//
// 每次返回新切片：调用方拿去改不会污染下一轮的判据。
func ConversationFaces() []ConversationFace {
	return []ConversationFace{
		{
			Iface:       (*port.History)(nil),
			Name:        "History",
			Owner:       "application/history（Application）",
			Unit:        "conversationunit",
			PortMethods: 2,
			State:       FaceServedByCarrier,
			Carrier:     (*port.Reads)(nil),
			Online:      []string{"session.history"},
		},
		{
			Iface:       (*port.MessageEdit)(nil),
			Name:        "MessageEdit",
			Owner:       "application/conversation/edit（EditApplication）",
			Unit:        "conversationunit",
			PortMethods: 1,
			State:       FaceServedByCarrier,
			Carrier:     (*port.MessageEdit)(nil),
			Online:      []string{"session.edit_and_fork"},
		},
		{
			Iface:       (*port.Queue)(nil),
			Name:        "Queue",
			Owner:       "application/conversation（QueueApplication）",
			Unit:        "conversationunit",
			PortMethods: 3,
			State:       FaceServedByCarrier,
			Carrier:     (*port.Queue)(nil),
			Online:      []string{"queue.reorder", "queue.recall", "queue.commit"},
		},
		{
			Iface:       (*port.ConversationSessions)(nil),
			Name:        "ConversationSessions",
			Owner:       "application/conversation（UnifiedApplication）",
			Unit:        "conversationunit",
			PortMethods: 3,
			State:       FaceServedByCarrier,
			Carrier:     (*port.ConversationSessions)(nil),
			Online:      []string{"conversation.view", "conversation.chat", "conversation.recover"},
		},
		{
			Iface:       (*port.HistorySearch)(nil),
			Name:        "HistorySearch",
			Owner:       "application/conversation/search（Application）",
			Unit:        "conversationunit",
			PortMethods: 1,
			State:       FaceServedByCarrier,
			Carrier:     (*port.HistorySearchActions)(nil),
			Online:      []string{"history.search"},
		},
	}
}
