// Package port 是**驱动层**的端口声明：一个驱动（TUI / GUI / bot / debug）要
// 「看板子上的会话」以及「走本地 owner」所需的面，**一个概念只有一处声明**。
//
// 为什么单独成包（而不是把 `tui.Dependencies` / `gui.Dependencies` 各留一份）：
//   - 两个前端原本各自声明同形接口，各自引用 `application.Snapshot` /
//     `application.Subscription` 等**进程内共享类型**，这些类型所在的包会把
//     `store/*`、`backend/engine/*`、`application/assembly` 整张图拖进驱动二进制
//     （`go list -deps ./tui` 实测可见）。驱动一旦连上板子，就不该再有引擎；
//   - 声明搬家（W1 lift & shift）之后，两个前端只做再导出，签名逐字同一份。
//
// 纪律（判据写在 `test/driver_imports_test.go`）：
//  1. 本包只 import 标准库 + `contract/*`（`contract/hub` 是线上方法表与协议回执，
//     `contract/protocol` / `contract/dto` 是端口签名里那些 DTO 的**真身**）；出现
//     **实现包**（application / store / backend / boot / kernel / middle …）就是分层塌了
//     ——注意 `kernel/event.Subscription` 因此进不来，`Subscribe*` 三条要接板侧
//     observer 通道才能过界（WORK-PLAN W2）；
//  2. 端口按 owner / unit 切分，一个端口一个用例组，禁止合成「驱动宽接口」；
//  3. 端口里不出现 `accepted`=「已经发生」这种假设：回合真实起止只认 `event`
//     推送里的 `turn.started` / `turn.completed|interrupted|failed`（D16）；
//  4. **两类类型并存，别混**：本包早期的端口用自造投影（`Snapshot` / `Row` / `Window`，
//     见 `read.go`，为了砍掉驱动用不到的字段）；W1 lift & shift 搬过来的端口直接用
//     `contract/protocol` / `contract/dto` 的真身（它们本来就是 `application.*` 的别名
//     所指）。判定顺序：能直接用契约真身就不要再刻投影——投影只会多一份要同步的形状。
//     `port.Snapshot`（投影，一屏）与 `protocol.Snapshot`（真身，整份）同名不同物，
//     各自的注释里写清了这一点。
//
// W1 之后，`gui/dependencies.go` 与 `tui/dependencies.go` 里**没有**自己的端口声明了
// （只剩两条因 `kernel/event` 与"窄投影"而暂留），三方前端共用这一份。
package port

import (
	"context"
	"encoding/json"
	"time"

	contractdto "github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// SessionSummary 是会话列表的一行（派生自板子的索引，不是 store 真相）。
//
// State / BusyReasons 只用于展示与「能不能淘汰」的提示，驱动不得据此推断写权：
// 写权只由租约决定。LastSeq 是**已落盘**的最后一条事件序号，观察者按
// (SessionID, Seq) 去重时必须与推送 seq 同一口径。
//
// Status / ApprovalCount / Unread / FailureKind 是板侧**读时投影**的状态事实
// （2026-12-10 F4：hub 是唯一 owner）。零值 = 板子没给（旧 hub / 未上报），
// 驱动必须原样透传"没有事实"（灰点），不得补一个 idle 或 false。
type SessionSummary struct {
	SessionID     string
	Title         string
	State         string
	LastSeq       uint64
	UpdatedAt     time.Time
	LastActiveAt  time.Time
	BusyReasons   []string
	Status        contractdto.SessionStatus
	ApprovalCount int
	Unread        bool
	FailureKind   string
	// IsSubsession 逐字搬运板侧的 `is_subsession`（B8-1）：hub 的
	// `session.list` 保留下级会话行，过滤是客户端的事，驱动不得替板子剔除。
	IsSubsession bool
}

// TurnRequest 是一条输入（`turn.on`）。
//
// ClientMsgID 是幂等键：同一个键重复投递由**板**去重，驱动可以放心重试。
type TurnRequest struct {
	SessionID   string
	ClientMsgID string
	Text        string
	Attachments []string
	// Dot 是 Dot master 会话输入的**渠道上下文**（v26 C-1，可选）。
	// im 驱动投递时带上（回复锚点 + 媒体引用）；其它前端 nil = 行为逐字不变。
	// 形状用 contract/hub 的真身（W1 判据：能直接用契约就不要再刻投影）。
	Dot *contracthub.DotTurnContext
}

// TurnReceipt 是 `turn.on` 的回执。
//
// Accepted 只表示「板受理了命令」，不表示回合已开始或已成功（D16）。
type TurnReceipt struct {
	Accepted bool
	TurnID   string
	Seq      uint64
}

// 中断模式词表（与契约逐字一致；未知模式由板显式拒绝）。
const (
	TurnOffInterrupt         = "interrupt"
	TurnOffCancelQueued      = "cancel_queued"
	TurnOffInterruptAndClear = "interrupt_and_clear"
)

// StopRequest 是中止一次回合（`turn.off`）。Mode 留空 = interrupt。
type StopRequest struct {
	SessionID   string
	ClientMsgID string
	TurnID      string
	Mode        string
}

// StopReceipt 是 `turn.off` 的回执（同样只表示受理）。
type StopReceipt struct {
	Accepted bool
	Seq      uint64
}

// ObservationOptions 是观察者的一次注册（`observer.register`）。
//
// Kind 决定这块驱动能收哪些帧（tui/gui/bot/dot/debug）；SessionIDs 为空表示全部
// 会话；QueueCap 是板侧有界队列容量，队满丢最新并推 `gap`（D15）。
// FromCursor 是重连补播起点：板返回 `replay → synced`，补播不产生重复副作用。
type ObservationOptions struct {
	ObserverID  string
	DriverID    string
	Kind        string
	SessionIDs  []string
	ProjectRoot string
	QueueCap    int
	FromCursor  uint64
}

// 推送种类（板→驱动）。逐字取自 `contract/hub` 的方法表。
const (
	PushEvent        = "event"
	PushSessionState = "session_state"
	PushBoardEvent   = "board_event"
	PushGap          = "gap"
	PushReplay       = "replay"
	PushSynced       = "synced"
	PushError        = "error"

	// PushLocalGap 是**驱动本地**合成的标记，不是线上方法：消费端读得慢到
	// 队列满时，客户端会丢最新帧并塞一条它进来。收到它的驱动必须按
	// `FromCursor`（或 LastSeq）重新注册补齐，不能把本地缺口当连续流。
	PushLocalGap = "local.gap"
)

// Push 是一条板→驱动的推送帧。
//
// Params 保留原始 JSON：驱动按 Method 各自解（event / gap / replay / synced 的
// 载荷形状不同），端口不替它们造一套统一结构——统一结构一旦与协议漂移，就成了
// 第三份真相。
type Push struct {
	Method    string
	SessionID string
	Seq       uint64
	Params    json.RawMessage
}

// IsEvent 判断这条推送是不是一条回合事件。
func (p Push) IsEvent() bool { return p.Method == PushEvent }

// HostEventView 是 `event` 推送里那条宿主事件（板的载荷套了一层）。
type HostEventView struct {
	// Kind 取值见 `contract/hub.HostEventKinds()`：回合事件
	// turn.started / item.delta / turn.completed / turn.interrupted /
	// turn.failed / notice，以及**事实类**事件
	// approval.opened / approval.closed / job.started / job.finished。
	//
	// 后两种（wi-p5-approval-truth 起）是驱动侧**不经 pull** 也能拿到待批卡的
	// 通道：`approval.opened` 的 payload 是 `contract/hub.ApprovalEventPayload`，
	// 带 decision_id 与可选的 interaction 投影（question/options/risk/…）。
	// 投影缺席 = 老宿主/老数据，驱动必须如实显示"投影缺失"，不许自己编一张卡。
	Kind    string
	At      string
	Payload json.RawMessage
}

// HostEvent 把 `event` 推送解成宿主事件视图；非 event 推送返回 false。
//
// 解不出来不静默丢弃：返回 false 让调用方显式计入「无法解释的帧」。
func (p Push) HostEvent() (HostEventView, bool) {
	if !p.IsEvent() || len(p.Params) == 0 {
		return HostEventView{}, false
	}
	var params struct {
		Payload json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(p.Params, &params); err != nil || len(params.Payload) == 0 {
		return HostEventView{}, false
	}
	var event HostEventView
	if err := json.Unmarshal(params.Payload, &event); err != nil {
		return HostEventView{}, false
	}
	return event, event.Kind != ""
}

// ShutdownMode 是收尾口径（与线上 `board.shutdown` 的 mode 同词表）。
type ShutdownMode string

// 收尾口径。
const (
	// ShutdownDrain：先让宿主自己收尾（等在途回合落盘），超时才强杀。
	ShutdownDrain ShutdownMode = "drain"
	// ShutdownForce：直接强杀。
	ShutdownForce ShutdownMode = "force"
)

// ShutdownRequest 是一次"整台机器收工"的请求（`board.shutdown`，v7）。
//
// Timeout 是**板的兜底预算**（不是驱动的等待时长）：到点还没收完的宿主会被
// `host.kill` 掉并留下 `failed` 记录。零值 = 板侧缺省（8s）。
type ShutdownRequest struct {
	Mode    ShutdownMode
	Timeout time.Duration
	// Wait asks the board to return only after all claimed sessiond hosts are
	// gone. It never waits for frontend/hub teardown.
	Wait bool
}

// ShutdownReceipt 是受理回执：Accepted 只表示"板认领了这批收尾"，
// Hosts 是**受理那一刻**在册的会话，不是"已经收完的"（真实收尾看推送/进程退出）。
type ShutdownReceipt struct {
	Accepted bool
	Hosts    []string
	Mode     ShutdownMode
}

// Residency 是驱动面的**收工口**（owner：板子）。
//
// 纪律：**级联不在这里做**。驱动只发一条命令，逐宿主的 drain/kill、超时兜底、
// 板自退全在板与 supervisor 侧（前端不是 owner，也做不到跨安装收尾）。
// 因此实现方只允许"把这条命令发出去并把回执翻译回来"，不得自己循环宿主。
type Residency interface {
	Shutdown(ctx context.Context, request ShutdownRequest) (ShutdownReceipt, error)
	// CloseFrontend asks the hub to revoke this caller connection and terminate
	// its frontend process. Other frontends and sessiond hosts are untouched.
	CloseFrontend(ctx context.Context) (FrontendCloseReceipt, error)
}

type FrontendCloseReceipt struct {
	Accepted   bool
	FrontendID string
	PID        int
}

// Catalog 是会话列表的读面（owner：板子的会话索引）。
type Catalog interface {
	ListSessions(ctx context.Context) ([]SessionSummary, error)
}

// Turns 是回合的命令面（owner：板子的路由 + 宿主的回合执行）。
//
// 两个方法都只回「受理」：真实起止以 event 推送为准。
type Turns interface {
	StartTurn(ctx context.Context, request TurnRequest) (TurnReceipt, error)
	StopTurn(ctx context.Context, request StopRequest) (StopReceipt, error)
}

// SessionActivityState is the hub-owned turn activity projection used by
// automation to wait for an accepted turn to reach a terminal event.
type SessionActivityState struct {
	LastSeq    uint64
	TurnActive bool
}

// SessionActivity is the optional read face implemented by hubclient.
type SessionActivity interface {
	SessionActivityFor(ctx context.Context, sessionID string) (SessionActivityState, error)
}

// Observations 是观察者面（owner：板子的推送扇出）。
//
// Observe 只成功一次：一个驱动连接一条观察者注册（多个观察者 = 多条连接）。
// 返回的通道由驱动持续消费；关闭连接后通道关闭。
type Observations interface {
	Observe(ctx context.Context, options ObservationOptions) (<-chan Push, error)
	Ack(ctx context.Context, cursors map[string]uint64) error
}
