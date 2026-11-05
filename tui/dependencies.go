package tui

// dependencies.go — TUI 自己的装配面（**声明已经搬走**，W1 lift & shift）。
//
// 与 `gui/dependencies.go` 同一条口径：端口声明在 `driver/port`（依赖面只有标准库 +
// `contract/*`），本文件只做再导出与装配表。这样 GUI/TUI/headless 三方共用同一批签名，
// 不再各自刻一份同形接口——那是"第二份实现"的入口。
//
// **两处例外**，都在下面的注释里写明原因：
//
//   - `EventReader`：三条订阅返回 `kernel/event.Subscription`（活对象，`driver/port`
//     不许 import `kernel`）→ 等 W2 接板侧 `observer.register/ack` 通道；
//   - `TurnStopper`：`*tui.DriverClient` 目前只接了 `turn.off` 一格（`CancelChat`），
//     即 `port.TurnControl` 的**窄投影**。等板上收口方法补齐、驱动客户端
//     实现整个 `port.TurnControl` 之后，这里退化为别名。
//
// 搬家台账（105 方法）见 `docs/2026-11-09-residency-and-startup/w1-contract-census.md`。

import (
	"context"

	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/kernel/event"
)

// SnapshotReader 是当前视图会话的快照读数（owner：session/viewstate 的快照用例；
// 驱动形态下由 `*tui.DriverClient` 的 `session.snapshot` 投影满足）。
type SnapshotReader = port.ViewSnapshot

// Submitter 把一条输入提交给当前视图会话。
type Submitter = port.Submitter

// SuggestReader 是输入框补全读数（owner：`application/input`；不过界，见 port/local.go）。
type SuggestReader = port.Completion

// InteractionWriter 裁决一条待决交互（同意/拒绝/取消）。
type InteractionWriter = port.InteractionResolver

// HistoryPager 是可见历史窗口的前后翻页。
type HistoryPager = port.History

// QueueEditor 是排队输入的编辑面（调换顺序 / 撤回到输入框）。
// 只在回合运行期间生效（队列只承载运行中接受的输入）。
type QueueEditor = port.Queue

// EffortSwitcher 是策略旋钮面（owner：`application/policy` 的 SwitchApplication）。
// TUI 只按 `SwitchEffort` 那一个键，但声明取整张旋钮面——同一个 owner 的第二份窄接口
// 就是第二份声明，边界唯一性优先。
//
// 注意：`SwitchEffort` 不带 ctx（档位是即时旋钮，owner 从未读过那个形参）。
type EffortSwitcher = port.Switches

// ToolRecordReader 是工具记录看板与开关面（owner：`application/execution/toolrecord`）。
type ToolRecordReader = port.ToolRecords

// SubagentLister 是**子代理读面**（`execution.subagent_list`，2026-11-09）。
//
// 形状逐字对齐契约回执 `contract/hub.SubagentListResult`，不自造 DTO：列表格取自
// `SubsessionSummary`（内嵌 `SubsessionIdentity` + state/seq/updated_at），与
// `board.state` 的 `Sessions[].subsessions` **同源同形**（同一份索引投影）。
//
// 它是**带 ctx 与 error** 的：这是跨进程的一次读，"板子不在了"与"这个会话没有子代理"
// 必须是两件可区分的事，界面不能把它们画成同一行。
type SubagentLister = port.Subagents

// EventReader 是视图事件订阅（唯一 owner：session/viewstate 的视图协调器）。
//
// **没有搬**：`event.Subscription` 是 `kernel/event` 的活对象（channel + 三个闭包），
// `driver/port` 的传递闭包门禁不许 import `kernel`（`test/driver_imports_test.go`）。
// 跨进程形态是板侧既有的 `observer.register/ack` + `event/gap/replay/synced` 帧，
// 见 WORK-PLAN W2。
type EventReader interface {
	Subscribe(buffer int) event.Subscription
	// SubscribeSession 订阅指定会话；空 sessionID = 跟随当前视图会话。
	SubscribeSession(sessionID string, buffer int) (event.Subscription, error)
	// AckEvents 回执已应用的投递水位，让板释放重放窗口。
	AckEvents(sessionID string, deliverySeq uint64)
}

// TurnStopper 中止正在进行的回合——`port.TurnControl` 的**窄投影**（只 `turn.off` 一格）。
//
// 为什么不直接 alias `port.TurnControl`：`*tui.DriverClient` 只接了 `CancelChat`
// 一条线上方法，另外四条（`BeginGracefulShutdown` / `AnyChatRunning` / `CancelAllChats`
// / `WaitForIdle`）是**本进程**的视图态与收尾编排，驱动客户端没有也不该有。等板上
// 收口方法补齐、驱动客户端实现整个 `port.TurnControl` 时，删掉这个声明换成别名。
//
// 形状与 `port.TurnControl.CancelChat` 逐字一致（含 D21 的 `error`）：驱动形态下
// `turn.off` 真的会失败（板子不可达 / 回执 accepted=false），进程内形态下则是
// "没有可停的回合"。TUI 因此能说清"为什么没停下来"，而不是按了没反应。
type TurnStopper interface {
	CancelChat(ctx context.Context, requestID string) (bool, error)
}

// Dependencies 是 TUI 需要的全部应用面：每个字段一个 owner，由 wiring/bootstrap 装配。
//
// Queue 与 ToolRecord 允许为 nil：未装配时分别给出明确提示、整块面板退场（C10：边缘模块
// 失败不许"什么都不说"）。这两条出口在旧形态里是运行时类型断言；改成显式 nil 判断后，
// 能力有无由装配表说话，界面代码不再探测自己的依赖。
type Dependencies struct {
	Snapshot    SnapshotReader
	Events      EventReader
	Submission  Submitter
	Completion  SuggestReader
	Interaction InteractionWriter
	Lifecycle   TurnStopper
	Effort      EffortSwitcher
	History     HistoryPager
	Queue       QueueEditor
	ToolRecord  ToolRecordReader
	// Subagents 允许为 nil：驱动尚未接上 `execution.subagent_list` 时（装配表没给），
	// 面板给出"未装配"的自述而不是空壳（判据同 ToolRecord 的退场口径）。
	Subagents SubagentLister
}
