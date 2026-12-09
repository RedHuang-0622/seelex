package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// 本文件是 P4（`wi-p4-driver-read`）的**驱动只读面**：三个方法的帧形状。
//
// 为什么必须升 ProtoVersion（D25）：新增了 `session.snapshot` / `session.history`
// 两个方法名。契约里"方法名是身份"，旧板子收到这两个名字只能回 `UNKNOWN_METHOD`，
// 而"静默成功"会让驱动把没执行的读当成读到了东西。已上线的 36 个方法名、字段与
// 13 个错误码**一字未改**——升版只因为加，不因为改（只加不删）。
//
// `interaction.answer` 不在此列：它从 P1 起就在方法表里（`methods.go`），本轮之前
// 只有契约没有实现（server 回 `METHOD_NOT_IMPLEMENTED`）。本轮把它接上，方法名与
// 语义都不动，因此它**不是**升版理由。
//
// 窗口口径只有一处：`limits.history_window`（`kernel/limit`，出厂 200）。
// 本包不另造窗口语义，也不在线上写死 200：板子在回执里报 `window_size` 与实际
// `limit`，驱动读回执就知道这块板的口径（见 `NormalizeReadLimit`）。

// 驱动只读面的两个新方法名在 `methods.go` 定义（方法表的唯一住处）；
// `interaction.answer` 从 v1 起就在同一张表里，本轮只是把它接上实现。

// DefaultReadLimit 是 `limit` 缺省值，与 `limits.history_window` 的出厂值一致。
//
// 它只是"驱动不说时板子用什么"，**不是**第二份窗口口径：板子的真实上限来自
// `Options.HistoryWindow`（装配层从 `kernel/limit` 读），回执里的 `window_size`
// 才是这块板的事实。
const DefaultReadLimit = 200

// 只读面的参数校验失败判据（ErrMissingSessionID 复用 identity.go 的那一个）。
var (
	ErrMissingInteraction = errors.New("hub: missing interaction_id")
	ErrMissingOptionID    = errors.New("hub: missing option_id")
	ErrInvalidReadLimit   = errors.New("hub: read limit must not be negative")
	ErrInvalidBeforeSeq   = errors.New("hub: before_seq must not be used with a tail read")
)

// ConversationToolCall 是线上一条工具调用宣告（逐字对应 `protocol.TranscriptToolCall`）。
//
// 为什么必须随 `ConversationRow` 上线：盘上 1 条 assistant 事件可携带多个并发工具调用
// 及入参（`arguments`），而翻页（`session.history`）和离线读面不带 `View`——缺少这批
// 持久事实时，驱动只能把工具行退化成无入参的空壳。
type ConversationToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments,omitempty"`
}

// ConversationRow 是线上一行会话内容（驱动渲染的唯一输入）。
//
// 为什么行身份（RowSeq + RowID）必须上线：滚动错位那次事故的根因是**驱动拿不到
// 行身份**，只能用 `scrollHeight` 增量猜视口位置，整页翻动时增量≈0，视口就停在
// 新页顶部。有了行身份，驱动可以用"锚点行"而不是尺寸差来还原视口。
//
// RowSeq 是会话内单调递增的**已落盘**序号，也是 `session.history{ BeforeSeq }`
// 的坐标；RowID 是存储侧的行身份（可为空——空表示这一行没有稳定身份，驱动必须
// 退化成按 RowSeq 对齐，不得按内容比对）。
//
// Kind / ReasoningContent / ToolCalls / ToolCallID / ToolName 均为 `omitempty`
// 增量字段，向后兼容旧板子/旧宿主：存在时驱动直接走与 sessiond 同源的
// `ProjectConversationEvents` 投影，不再因 `session.history` 缺 `View` 或合并丢入参。
type ConversationRow struct {
	RowSeq           uint64                 `json:"row_seq"`
	RowID            string                 `json:"row_id,omitempty"`
	Kind             string                 `json:"kind,omitempty"`
	Role             string                 `json:"role"`
	Content          string                 `json:"content"`
	ReasoningContent string                 `json:"reasoning_content,omitempty"`
	ToolCalls        []ConversationToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string                 `json:"tool_call_id,omitempty"`
	ToolName         string                 `json:"tool_name,omitempty"`
	At               time.Time              `json:"at,omitempty"`
}

// ReadWindow 是一页在会话窗口里的位置。四个字段都是**事实**（F2/F3）：
//
//   - Limit / WindowSize：这次实际用的条数与这块板的 `limits.history_window`；
//   - HasMore：`NextBeforeSeq` 之前还有行（false = 到头了，驱动不要继续请求）；
//   - SeamFound：请求的 `BeforeSeq` 在会话里存在（false = 被压缩/删除/越界，
//     驱动必须按回执里的行重建锚点，不得假设"我上传的接缝一定在"）。
type ReadWindow struct {
	Limit         int    `json:"limit"`
	WindowSize    int    `json:"window_size"`
	HasMore       bool   `json:"has_more"`
	SeamFound     bool   `json:"seam_found"`
	NextBeforeSeq uint64 `json:"next_before_seq,omitempty"`
}

// InteractionOption 是待决项的一个选项（逐字对应 `contract.ApprovalOption`）。
type InteractionOption struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
}

// InteractionView 是"本会话当前待决项"的线上投影。
//
// 它与 `contract/approval.go` 的 `ApprovalRequest` **同一形状、同一语义**，只是
// 场域从"进程内"变成"线上"：`ID` = ApprovalRequest.ID，`Options` 保序（顺序就是
// 界面上 1/2/3 的顺序），`Risk` 取 `low|medium|high`，`TimeoutMS` = 超时后**默认
// 不执行**的剩余毫秒（0 = 无超时）。这里不新增 HITL 十字段：那批字段属于
// `docs/arch/hitl-control-plane.md` 的 H0，扩进审批面时必须同步升版并同时改
// 三处（contract/approval.go、broker、本形状）。
type InteractionView struct {
	ID        string              `json:"id"`
	Question  string              `json:"question,omitempty"`
	Options   []InteractionOption `json:"options,omitempty"`
	Risk      string              `json:"risk,omitempty"`
	ToolName  string              `json:"tool_name,omitempty"`
	Preview   string              `json:"preview,omitempty"`
	TimeoutMS int64               `json:"timeout_ms,omitempty"`
	// Proposal 是 HITL 十字段的**原样透传**（`contract/protocol.Proposal` 的
	// JSON 字节），板子不解析它、也不重新组织它：它只负责把"宿主在什么信息下
	// 开的这张卡"原封不动带到读面（驱动/看板），让卡片能回答
	// 「做什么/凭什么/最坏如何/怎么撤」。
	//
	// 为什么不在这里再定义一份十字段结构：`contract/hub` 的口径是**只依赖标准库**
	// （见包注释），而形状的事实源在 `contract/protocol`。复制一份等于给"同一张卡
	// 两套字段名"开口子；`json.RawMessage` 让板子保持"只搬运、不解释"的角色。
	// 缺席（老宿主/老数据）不是错误：读面必须如实显示"这张卡没有提案"。
	Proposal json.RawMessage `json:"proposal,omitempty"`
	// Execution 是进程类调用的计划执行面摘要（2026-11-20 沙箱改造 M5）：
	// `model.Interaction.Execution` 的**原样 JSON**（与 Proposal 同款透传纪律：
	// 板子不解释、不造第二份真相）。缺席 = 非进程类或老宿主，读面不渲染。
	Execution json.RawMessage `json:"execution,omitempty"`
}

// SessionSnapshotParams 是 `session.snapshot` 的参数。
//
// Limit<=0 表示"用板子的窗口大小"。Limit 大于 `window_size` 时板子按
// `window_size` 截断并在回执的 `window.limit` 里如实回报（不静默放大）。
type SessionSnapshotParams struct {
	SessionID string `json:"session_id"`
	Limit     int    `json:"limit,omitempty"`
}

// Validate 校验参数（空会话号与负数上限一律显式拒绝）。
func (p SessionSnapshotParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return ErrMissingSessionID
	}
	if p.Limit < 0 {
		return fmt.Errorf("hub: session.snapshot: %w", ErrInvalidReadLimit)
	}
	return nil
}

// SessionSnapshotResult 是 `session.snapshot` 的回执：会话的一屏 + 元信息。
//
// `Interaction` 是本会话当前待决项（nil = 没有），也是驱动渲染审批面的唯一来源：
// 驱动不该自己攒一份待决表，板子的 `approvals`（`host.approval.open/closed`）才是。
type SessionSnapshotResult struct {
	SessionID   string            `json:"session_id"`
	State       SessionState      `json:"state"`
	Title       string            `json:"title,omitempty"`
	Rows        []ConversationRow `json:"rows"`
	Window      ReadWindow        `json:"window"`
	Interaction *InteractionView  `json:"interaction,omitempty"`
	GeneratedAt time.Time         `json:"generated_at"`
	// View is the owning sessiond's complete session-scoped frontend snapshot.
	// It is opaque to the hub: list membership stays in the board index, while
	// runtime/task/tool/tracing facts stay with the session host.
	View json.RawMessage `json:"view,omitempty"`
}

// SessionHistoryParams 是 `session.history` 的参数：向前翻一页。
//
// BeforeSeq 的语义是**接缝行，含**（inclusive），这是本方法最容易被写错的一条：
//
//   - `BeforeSeq == 0` → 读最新一页（tail）；
//   - `BeforeSeq > 0` → 读"以该行为**最后一行**"的一页，即行区间
//     `(before_seq-limit, before_seq]`，按 RowSeq 升序。
//
// 为什么必须"含接缝行"而不是"严格早于"：严格早于意味着相邻两页**零重叠**，
// 驱动手上那页的第一行在新页里不存在，锚点必然失效（`docs/2026-09-11-session-history-paging-wheel`
// 记录的那次整窗翻页丢锚点事故）。含接缝行把重叠做成了**协议保证**：下一页的
// 最后一行就是上一页的第一行，驱动永远有一个真实行可以钉视口。
type SessionHistoryParams struct {
	SessionID string `json:"session_id"`
	BeforeSeq uint64 `json:"before_seq,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

// Validate 校验参数。
func (p SessionHistoryParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return ErrMissingSessionID
	}
	if p.Limit < 0 {
		return fmt.Errorf("hub: session.history: %w", ErrInvalidReadLimit)
	}
	return nil
}

// SessionHistoryResult 是 `session.history` 的回执。
//
// 判据（相邻页有重叠、无跳页、无空洞）由 `Window.SeamFound` + 行区间共同保证：
// 驱动拿第一行的 `RowSeq` 作为下一页的 `BeforeSeq`，就能一页页往回走。
type SessionHistoryResult struct {
	SessionID string            `json:"session_id"`
	Rows      []ConversationRow `json:"rows"`
	Window    ReadWindow        `json:"window"`
}

// SessionInputIndexParams 是 `session.input_index` 的参数。
//
// 回执直接复用 `contract/protocol.SessionInputIndex`（不另造一份形状：
// 索引的 window/loaded 语义属于 protocol 层，板子只负责路由与翻译）。
type SessionInputIndexParams struct {
	SessionID string `json:"session_id"`
}

// Validate 校验参数（空会话号显式拒绝，不静默成空索引）。
func (p SessionInputIndexParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return ErrMissingSessionID
	}
	return nil
}

// InteractionAnswerParams 是 `interaction.answer` 的参数（裁决一条待决项）。
//
// ClientMsgID 是幂等键：同一个键重复投递由板子去重（与 `turn.on` 同一取向），
// 驱动可以放心重试。OptionID 必须是待决项 `Options` 里的某个 ID——板子不认
// "随便传个字符串"（认了就等于把"取消"记成"同意"）。
type InteractionAnswerParams struct {
	SessionID     string `json:"session_id"`
	InteractionID string `json:"interaction_id"`
	OptionID      string `json:"option_id"`
	ClientMsgID   string `json:"client_msg_id,omitempty"`
}

// Validate 校验参数。
func (p InteractionAnswerParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return ErrMissingSessionID
	}
	if strings.TrimSpace(p.InteractionID) == "" {
		return fmt.Errorf("hub: interaction.answer: %w", ErrMissingInteraction)
	}
	if strings.TrimSpace(p.OptionID) == "" {
		return fmt.Errorf("hub: interaction.answer: %w", ErrMissingOptionID)
	}
	return nil
}

// InteractionAnswerResult 是 `interaction.answer` 的回执。
//
// Accepted 只表示**板子受理并转给了宿主**，不表示裁决已在宿主侧生效——与
// `turn.on` 同一取向（D16：真实结果只认事件）。待决项消失的证据是板子随后推的
// `host.approval.closed`（会话状态随之不再 busy=awaiting_approval）。
type InteractionAnswerResult struct {
	Accepted      bool   `json:"accepted"`
	InteractionID string `json:"interaction_id"`
	OptionID      string `json:"option_id"`
	Seq           uint64 `json:"seq,omitempty"`
}

// NormalizeReadLimit 把驱动给的上限收敛到板子的窗口口径。
//
// 这是**唯一**的 limit 收敛实现：板子用它，驱动也可以在本地预览时用它，
// 两边不会各写一份"200"。规则：
//   - limit <= 0 → windowSize（缺省 = DefaultReadLimit）；
//   - limit > windowSize → windowSize（不放大小窗口）；
//   - windowSize <= 0 → DefaultReadLimit（装配没给值时的兜底，不是新口径）。
func NormalizeReadLimit(limit, windowSize int) int {
	if windowSize <= 0 {
		windowSize = DefaultReadLimit
	}
	if limit <= 0 || limit > windowSize {
		return windowSize
	}
	return limit
}
