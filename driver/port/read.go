package port

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// 本文件是驱动**只读面**的端口：会话的一屏、向前翻页、裁决一条待决项。
//
// 三个方法对应 `contract/hub` v2 的三个线上方法（`session.snapshot` /
// `session.history` / `interaction.answer`）。形状与 `application.Snapshot` 的
// 对齐表在 `docs/2026-11-02-driver-remote-ports/README.md`：这里**只放驱动渲染
// 需要的字段**，不放进程内视图状态（选中项、输入框草稿、锁、取消函数都不上线）。
//
// 两条硬纪律（判据在 `test/driver_imports_test.go`）：
//   - 本包只 import 标准库——这里出现的类型是投影，不是 `application` 的别名；
//   - 行身份（Row + Window）必须一路带到渲染层：视口还原只能靠行，不能靠
//     `scrollHeight` 增量（P0 那次整窗翻页丢锚点就是靠尺寸差猜的）。

// RowToolCall 是一行助手事件中宣告的单次工具调用（纯标准库投影，与
// `contract/hub.ConversationToolCall` 同形）。
type RowToolCall struct {
	ID        string
	Name      string
	Arguments string
}

// Row 是一行会话内容。Seq 是会话内单调递增的已落盘序号，也是翻页坐标。
type Row struct {
	Seq              uint64
	ID               string
	Kind             string
	Role             string
	Content          string
	ReasoningContent string
	ToolCalls        []RowToolCall
	ToolCallID       string
	ToolName         string
	At               time.Time
}

// Window 是一页在会话窗口里的位置（全是事实，不含推测）。
//
// HasMore=false 表示到头了（不要再请求）；SeamFound=false 表示你上传的接缝行
// 在会话里已经不存在（被压缩/删除/越界），必须按回执里的行重建锚点。
type Window struct {
	Limit         int
	WindowSize    int
	HasMore       bool
	SeamFound     bool
	NextBeforeSeq uint64
}

// InteractionOption 是待决项的一个选项（顺序即界面上的 1/2/3）。
type InteractionOption struct {
	ID    string
	Label string
}

// Interaction 是一条待决项（`contract.ApprovalRequest` 的线上投影）。
//
// Proposal / Execution 是**原样透传**的两格（不是本包解释过的结构）：板子的
// `contract/hub.InteractionView` 自 v4 起带 `proposal`（HITL 十字段）、
// sandbox M5 起带 `execution`，本投影必须逐字搬运，否则驱动重建出来的卡片就
// 落到"本卡没有提案"那条降级渲染上——审批面丢证据 = 让人凭语气拍板
// （hitl-control-plane §3.1 I2）。这里不解析、不补默认值：缺席就是缺席。
type Interaction struct {
	ID       string
	Question string
	Options  []InteractionOption
	Risk     string
	ToolName string
	Preview  string
	Timeout  time.Duration
	// Proposal 是提案十字段的原样 JSON（`contract/protocol.Proposal`）。
	Proposal json.RawMessage
	// Execution 是计划执行面摘要的原样 JSON（`dto.ExecutionSummary`）。
	Execution json.RawMessage
}

// Snapshot 是会话的当前一屏 + 元信息。
type Snapshot struct {
	SessionID   string
	State       string
	Title       string
	Rows        []Row
	Window      Window
	Interaction *Interaction
	GeneratedAt time.Time
	// View is the sessiond-owned frontend projection carried opaquely through
	// the hub. Driver projection may use it, but must not infer hub catalog
	// membership from it.
	View json.RawMessage
}

// HistoryPage 是向前翻的一页。
type HistoryPage struct {
	SessionID string
	Rows      []Row
	Window    Window
}

// AnswerRequest 是一条裁决（幂等键由板子去重，驱动可以放心重试）。
type AnswerRequest struct {
	SessionID     string
	InteractionID string
	OptionID      string
	ClientMsgID   string
}

// AnswerReceipt 是裁决的受理回执。
//
// Accepted 只表示板子受理并转给了宿主，不表示裁决已在宿主侧生效——待决项真的
// 消失的证据是随后的 `host.approval.closed` / 会话状态不再 awaiting_approval。
type AnswerReceipt struct {
	Accepted      bool
	InteractionID string
	OptionID      string
	Seq           uint64
}

// Reads 是会话内容的只读面（owner：板子的只读方法）。
//
// Snapshot 的 limit<=0 = 用板子的窗口大小（`limits.history_window`）；返回值里的
// Window.WindowSize 就是这块板的事实口径。
//
// History 的 beforeSeq **含接缝行**：返回页的最后一行就是上一页的第一行，
// 所以相邻页必然重叠 ≥1 行。驱动翻页一律把当前页第一行的 Seq 当下一页的
// beforeSeq（beforeSeq=0 表示读最新一页）。
type Reads interface {
	Snapshot(ctx context.Context, sessionID string, limit int) (Snapshot, error)
	History(ctx context.Context, sessionID string, beforeSeq uint64, limit int) (HistoryPage, error)
}

// DurableEvent is one transcript row used for gap recovery. DeliverySeq is not
// present: it belongs to the live lane, while SourceSeq is the durable cursor.
type DurableEvent struct {
	SourceSeq uint64          `json:"source_seq"`
	Kind      string          `json:"kind,omitempty"`
	At        time.Time       `json:"at,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

// EventPage is one bounded page from the durable session event source.
type EventPage struct {
	SessionID    string         `json:"session_id"`
	Events       []DurableEvent `json:"events"`
	NextAfterSeq uint64         `json:"next_after_seq"`
	HasMore      bool           `json:"has_more"`
}

// EventReads is the optional durable recovery reader.
type EventReads interface {
	Events(ctx context.Context, sessionID string, afterSeq uint64, limit int, kinds []string) (EventPage, error)
}

// Attachment is one atomic `session.attach`（v23）回执：驱动回会话的挂接结果。
//
// Snapshot 与 session.snapshot 同形状（基线一屏 + 宿主视图现场）；Watermark 是
// source_seq 坐标的拼缝（基线已覆盖到它，Catchup 从它之后开始）；HostEpoch 是
// 当前宿主期号，驱动把它随本地缓存一起记住，下次挂接带回——期号对不上时回执
// 显式 Resync="full"，本地缓存必须整份重装。形状全部复用既有投影（Snapshot /
// EventPage），不定义第二份行形状。
type Attachment struct {
	Snapshot  Snapshot
	HostEpoch uint64
	Watermark uint64
	Catchup   *EventPage
	// CatchupRows 是 Catchup 的行投影（TranscriptEvent payload → Row，由
	// hubclient 统一转换，消费者不再各自解码一次）。Catchup 保留原始页是为了
	// 需要推进书签的调用方（NextAfterSeq）；需要渲染行的走这里。
	CatchupRows []Row
	Resync      string
}

// ErrAttachSessionNotFound 表示挂接目标会话已不存在（已被删除）。
// DriverView 据此清理该会话的本地书签——书签是派生缓存，会话没了就该退场。
var ErrAttachSessionNotFound = errors.New("attach: session not found")

// Attacher is the optional atomic attach reader（B3；v24 增 noWake）。
//
// noWake 是请求方的唤醒声明：true = 后台书签轮询——宿主未绑定时板子不得拉起
// 宿主进程，直接回 HOST_UNREACHABLE（被 LRU 淘汰的会话若被轮询唤醒复活，板上
// 会出现"唤醒↔淘汰"死循环）；false（前台：用户回到会话）照常唤醒。单一方法的
// 布尔参数，不为后台轮询造第二个近似方法。
type Attacher interface {
	Attach(ctx context.Context, sessionID string, afterSourceSeq, knownHostEpoch uint64, limit int, noWake bool) (Attachment, error)
}

// Answers 是人裁决面（owner：板子的审批路由 + 宿主的审批 broker）。
type Answers interface {
	AnswerInteraction(ctx context.Context, request AnswerRequest) (AnswerReceipt, error)
}
