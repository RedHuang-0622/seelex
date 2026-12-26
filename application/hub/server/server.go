// Package server 是控制板的 RPC 服务端（P1：会话索引 + 路由 + hello 握手 + 推送面）。
//
// 边界（实施规格 §1 D8/§4 P1）：
//   - 只做「驱动 → 板」的方法面：索引类方法接 `application/hub.SessionIndex`，
//     租约类接 `application/hub.LeaseArbiter`，观察者推送接 `application/hub.Fanout`；
//   - 没接线/没装配的方法必须得到明确的「未实现」错误，不得静默成功
//     （静默成功＝驱动把没执行当已执行）；
//   - 不做权限判定（P1 的边界）：但连接必须携带 install_id 且与 endpoint 一致，
//     这是身份，不是权限——认错 hub 会让驱动把命令发给别人的板子。
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	contractport "github.com/RedHuang-0622/seelex/contract/port"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// 本地拒绝码：不在 §3 的 13 个协议错误码内，与 contract/hub.LocalCodeUnknownMethod
// 同一取向——「13 个码」是与驱动约定的拒绝语义，本地流程性错误不许去污染它。
const (
	// LocalCodeMethodNotImplemented 表示方法在契约方法表内、但本里程碑还没接线。
	LocalCodeMethodNotImplemented = "METHOD_NOT_IMPLEMENTED"
	// LocalCodeBadFrame 表示一行既不是合法 JSON、也不是可识别的帧。
	LocalCodeBadFrame = "BAD_FRAME"
	// LocalCodeFrameTooLarge 表示一帧超过 contract/hub.MaxFrameBytes。
	LocalCodeFrameTooLarge = "FRAME_TOO_LARGE"
	// LocalCodeReclaimFailed 表示已通过协议解析的跨会话回收在执行阶段失败。
	LocalCodeReclaimFailed = "RECLAIM_FAILED"
)

// ErrNilIndex / ErrNilListener 是装配期的显式失败：没有索引就没有可回答的方法，
// 没有监听端就没有服务；两者都不该被「空实现」掩盖。
var (
	ErrNilIndex    = errors.New("hub/server: SessionIndex 为空")
	ErrNilListener = errors.New("hub/server: Listener 为空")
)

// Options 是一次服务端装配的全部输入。
type Options struct {
	// Hub 是本板自己的身份（InstallID/PID/StartedAt/BootID/ProtoVersion）。
	// hello 的 expected_hub 逐段与它比对；它是 endpoint 文件的同一份数据。
	Hub contracthub.HubUPID
	// Index 是会话索引（派生数据）。P1 只读 + 索引类方法落在这里。
	Index apphub.SessionIndex
	// WorkspaceBinder 是「会话 → 工作区归属」的窄端口（M1）：session.create
	// 携带 workspace_id 时当场写入绑定表（I3 一步成型），Wake 时据此把归属传给宿主。
	WorkspaceBinder apphub.SessionWorkspaceBinder
	// Leases 是每会话写权的仲裁端口（wi-p1-lease）。P1 的约定：
	// **nil = 未装配**（hub 不知道数据根），此时 host.register/heartbeat/append/
	// deregister 一律显式回 METHOD_NOT_IMPLEMENTED 并说明缺 `--store-path`——
	// 绝不退化成"内存里记一个 epoch 先跑起来"（D9：epoch 只能在 store）。
	Leases apphub.LeaseArbiter
	// Push 是观察者推送面（wi-p1-push-rpc）。**nil = 未装配**：此时
	// observer.register/ack/unregister 一律显式回 METHOD_NOT_IMPLEMENTED——
	// 没有扇出器就没有队列、seq 与 gap，回"已登记"等于让驱动永远等一次不会来的推送。
	// 由 boot.RunHub 默认装配（application/hub.Fanout）。
	Push *apphub.Fanout
	// Listener 由 boot 装配（Windows 命名管道 / Unix 域套接字）。
	Listener Listener
	// EventHistory is the read-only legacy event source used for migration and
	// orphan-approval reconstruction. It never authorizes hub-side writes.
	EventHistory apphub.EventLogReader
	// Limits 的 MaxLiveHosts 是唯一淘汰阈值。MaxIdleMinutes 仅为旧配置兼容保留，
	// 不参与当前淘汰判定（容量未超限时空闲宿主常驻）。
	Limits apphub.LRULimits
	// Launcher 把"已淘汰的会话"拉回一个有宿主的会话（wi-p3-lru 的唤醒）。
	// **nil = 不能唤醒**：turn.on 指向没有宿主的会话时显式回 HOST_UNREACHABLE，
	// 绝不"先受理、指望它以后自己起来"。
	Launcher apphub.HostLauncher
	// DrainTimeout 是淘汰时等宿主优雅收尾的上限（缺省 = LeaseTTL，30s）。
	DrainTimeout time.Duration
	// WakeTimeout 是唤醒后等 host.register 的上限（缺省 20s：进程启动 + 装配 + 注册）。
	WakeTimeout time.Duration
	// Now 可注入，便于测试 hello 与 board.state 的时间戳；nil 用 time.Now。
	Now func() time.Time
	// WriteTimeout 是**连接写超时**（wi-p3-backpressure）：一条连接上任何一次写
	// 系统调用的上界。0 取 DefaultWriteTimeout（5s）；**不提供"无上界"选项**——
	// 没有上界的写会让一个不读的驱动把 hub 的推送协程按在系统调用里，
	// 只能靠关连接收场（P1 的遗留形态，见 write_timeout.go）。
	WriteTimeout time.Duration
	// SweepInterval 是空闲收敛定时扫描的间隔（wi-p4-gui-tray 补的 P3 缺口）。
	// 0 = DefaultSweepInterval（30s）；**<0 = 不启定时器**（装配方自己驱动 sweep，
	// 例如测试）。它只决定"多久看一次"，判据仍然是 LastActiveAt + Busy + Limits，
	// 定时器自己不写 LastActiveAt——所以轮询 session.list 依然不算活动。
	SweepInterval time.Duration
	// Out 是服务端日志去处（连接建立/拒绝一行）；nil 表示不输出。
	Out io.Writer
	// Reads 是会话内容的只读端口（wi-p4-driver-read，wire 方法 session.snapshot /
	// session.history）。**nil = 走宿主隧道**（W4）：读的执行体在 sessiond，板只做路由
	// （见 host_reads.go）。注入实现只用于测试/装配方，不是生产默认。
	//
	// 两种来源都不回空页：没有宿主绑定时显式回 HOST_UNREACHABLE（见 readFailure），
	// 绝不回一条"看起来这个会话没有历史"的空页。
	Reads apphub.SessionReads
	// EditFork owns board-side child creation for session.edit_and_fork.
	// nil preserves the legacy in-process route for mono/test assemblies.
	EditFork apphub.EditForker
	// SessionDataDeleter deletes a session's persisted data hub-side（休眠会话
	// 删除不走唤醒）。nil = 无 store 装配，session.delete 对休眠会话回
	// HOST_UNREACHABLE（与旧行为一致）。
	SessionDataDeleter apphub.SessionDataDeleter
	// Dots 是 Dot 注册表的板侧窄端口（v26；boot/hubapp 用 store/dot 装配）。
	// nil = 未装配：dot.list/dot.edit 显式回 METHOD_NOT_IMPLEMENTED。
	Dots apphub.DotRegistry
	// DotPointers 是 Dot 任务会话指针与管辖权的板侧窄端口（v29；boot/hubapp 装配）。
	// nil = 未装配：dot.session.* 与 dot.share/revoke 显式回 CAPABILITY_MISSING。
	DotPointers apphub.DotSessionPointers
	// ChatSessions 是聊天会话索引的只读窄端口（v30 D4；boot/hubapp 用
	// store/chatsession 装配）。nil = 未装配：turn.on 不做聊天仲裁（v29 语义）。
	ChatSessions apphub.ChatSessionLookup
	// ChatContextBuffer 是群聊静默记账的旁路缓冲（v30 D4；boot/hubapp 装配）。
	// nil = 未装配：群聊未 @ 的回合退回普通投递。
	ChatContextBuffer apphub.ChatContextBuffer
	// ChatSessionsManager 是聊天会话写面（v30 D4/S03/S08；boot/hubapp 装配）。
	// nil = 未装配：dot.chat.* 显式回 CAPABILITY_MISSING。
	ChatSessionsManager apphub.ChatSessionManager
	// DispatchBoard 是任务派发 KV 账本的板侧写读面（v30 M3；boot/hubapp 装配）。
	// nil = 未装配：dot.dispatch.* 显式回 CAPABILITY_MISSING。
	DispatchBoard apphub.DispatchBoardManager
	// DispatchSettlement 是 Worker 回合终态的看板回写口（v30 M3，S13/S21）。
	// nil = 未装配：Worker 终态不回写看板（直读账本仍见 running）。
	DispatchSettlement apphub.DispatchSettlementSink
	// ManageFrontendLifecycle enables hub-owned frontend close/kill and the
	// sessiond -> frontend -> hub global shutdown order.
	ManageFrontendLifecycle bool
	// FrontendKiller terminates one frontend PID after its hub connection is
	// revoked. nil makes frontend.close explicitly unavailable.
	FrontendKiller func(pid int) error
	// HostInvokeTimeout 是 host.invoke 等回执的上限（缺省 DefaultHostInvokeTimeout = 15s）。
	HostInvokeTimeout time.Duration
	// Graph 是会话指针图的内存索引（B2-2 建、B3 起消费）：Wake 先按图把上级叫齐，
	// 下级会话以 --role=subsession 拉起。nil = 不按图启动（旧行为，逐字不变）。
	Graph *apphub.SessionGraph
	// ChildSpawnMaxPerParent 是每个上级会话允许派发的**在册**下级上限（session.create
	// 带 child 时的闸门）。<=0 = 不设上限（出厂放开，2026-12-17）；正数 = 显式上限。
	ChildSpawnMaxPerParent int

	// HistoryWindow 是驱动读面的窗口口径（`limits.history_window`，出厂 200）。
	// 零值 = contracthub.DefaultReadLimit。**只此一处**：limit 收敛一律走
	// contracthub.NormalizeReadLimit，别处不再写第二个 200。
	HistoryWindow int
	// OrphanLedger 是孤儿审批处置的入账口（wi-p5-orphan，wire 方法 orphan.list /
	// orphan.dispose）。**nil = 未装配**：orphan.dispose 一律显式回
	// METHOD_NOT_IMPLEMENTED，绝不"只改内存状态、不入账"——处置没入账等于没处置
	// （重启即复活，而人会以为自己处理过了）。
	OrphanLedger apphub.OrphanLedger
	// SessionResidency is the board-side busy/residency unit, injected by the
	// composition root.
	SessionResidency apphub.SessionResidency
	// SessionStatus 是 hub 唯一拥有的**展示状态事实账本**（未读 / 模型原因失败）
	// 与驻留计数的注入口（F4：hub 是唯一写者与 owner）。
	//
	// nil = 未装配（纯传输测试 / 旧装配）：session.list 的行不带 unread/failure_kind，
	// 状态点退化为只按 status 上色——不伪造。宿主上报的 `session.status*` 事件在
	// nil 时仍被消费（不冒充成会话时间线事件），只是没有账本可写。
	SessionStatus apphub.SessionStatusLedger
	// StatusBroadcastInterval 是状态事实广播的**合并窗口**（F4）。
	// 0 = DefaultStatusBroadcastInterval；<0 = 不合并（逐条立即广播，仅测试用）。
	StatusBroadcastInterval time.Duration
	// BoardPresence is the observability projection unit, injected by the
	// composition root.
	BoardPresence apphub.BoardPresence
	// SubagentProjection is the idempotent board projection for subagent rows.
	SubagentProjection apphub.SubagentProjection
	// Settings is the hub-owned versioned settings source. nil keeps pure
	// transport tests independent of that implementation; policy.write and
	// host.register then explicitly omit the settings snapshot.
	Settings apphub.SettingsOwner
	// BuildID 是本板二进制的构建标识（P3：`<产物名>@<version>+proto<N>`）。
	// 它只用于握手回执与兼容矩阵校验，不参与任何判定。
	BuildID string
	// TopologyRouter / TopologyLogs / ViewLeases 是泛化通信拓扑与 UI 按需租约的可选板侧窄端口。
	TopologyRouter contractport.TopologyRouter
	TopologyLogs   contractport.TopologyLogReader
	ViewLeases     contractport.ViewLeaseManager
	// DraftPluginCatalog 为 split 模式冷启动空草稿（尚未唤醒 sessiond）提供静态插件目录投影，
	// 避免前端插件页在空草稿期显示 0 / 暂无插件（不触发任何 sessiond 唤醒）。
	DraftPluginCatalog func() []protocol.PluginInfo
	// DraftAgentProfileCatalog 为 split 模式冷启动空草稿提供完整子代理 Role 目录投影（出厂 + 用户自建）。
	DraftAgentProfileCatalog func() []dto.AgentProfile
	// ExitWhenDrained 让板在**一次 board.shutdown 收尾完成**之后自己退（P2）。
	//
	// 注意它等的信号是 board.shutdown 的"在册清零"，不是"现在没有宿主"——
	// 一块空板子常驻着是正常态（前端随时可能回来）。缺省 false = 只收宿主不退出
	// （P2 的回滚口径：方法保留、开关关掉即回到"只断连接"）。
	ExitWhenDrained bool
	// TelemetryBuiltinScript 是内置外挂监控脚本路径（scripts/telemetry-sidecar.py）。
	// 为空时 custom 模式仍可用，builtin 模式返回明确错误。
	TelemetryBuiltinScript string
	// TelemetryPipe 透传给外挂监控子进程的 SEELEX_HUB_PIPE 环境变量。
	TelemetryPipe string
	// ToolCapabilities 是板侧工具族开关（computer_use / browser_use）读写处理器。
	ToolCapabilities apphub.ToolCapabilityHandler
	// BrowserActions 是板侧受控浏览器控制兜底处理器（宿主未在线或跨会话操作时使用）。
	BrowserActions apphub.BrowserActionHandler
	// ResolveSubagentRole 是派发期角色（Agent Profile）校验面：dot.dispatch.create
	// 批量派发 Worker 时逐条校验 role_id，返回实际生效的角色与违规说明（空 = 合法；
	// 未知/非法角色返回「生效角色」与「不成立的理由」：fault 非空 = 角色不成立，调用点据此在派发前拒绝（不回退、不落账））。nil = 未装配角色目录，role_id
	// 原样落账（旧行为）。
	ResolveSubagentRole func(roleID string) (effective string, fault string)
	// WorkerPlugins 是派发期 Worker 插件存在性校验面（已安装插件目录的唯一判据，
	// 由组合根注入；Dot 工具层不维护第二份名单）。nil = 未装配：跳过存在性校验，
	// 生效插件名按 dto.EffectiveWorkerPlugin 落账（与 ResolveSubagentRole nil 同口径）。
	WorkerPlugins apphub.WorkerPluginCatalog
	// Memory 是记忆系统 v2（memory.* 与 session.composer_activity）的板侧路由端口
	// （由 boot/hubapp.HubMemoryRouter 结构满足）。nil = 未装配：显式回 CAPABILITY_MISSING。
	Memory MemoryDispatcher
}

// Server 是一个监听端 + 若干连接的集合。
type Server struct {
	// hostCallsMu / hostCalls 是 host.invoke 的等待登记（id → 回执通道）。
	// 只在板 → 宿主的请求/回执配对上使用；驱动连接的回执不走这里。
	hostCallsMu sync.Mutex
	hostCalls   map[string]*hostCall
	hostCallSeq uint64
	opts        Options

	mu       sync.Mutex
	closed   bool
	closeOne sync.Once
	conns    map[io.Closer]struct{}
	wg       sync.WaitGroup

	// pushWG 数的是"逐连接推送循环"（与 wg 分开：Shutdown 要能先停推送、再等在途连接）。
	pushWG sync.WaitGroup
	// loops 是当前在跑的推送循环（按连接登记）。只用于 Shutdown 的"先停推送"，
	// 不参与任何推送语义（谁收哪条事件只看 Fanout 的观察者表）。
	loopsMu sync.Mutex
	loops   map[*connState]struct{}

	// pushFailMu 保护 pushFailures：写帧超时（对端不读）的现场记录
	// （wi-p3-backpressure）。只追加、不清理——它是判据与运维的读面。
	pushFailMu   sync.Mutex
	pushFailures []PushWriteFailure

	// hostMu 保护 hosts：**路由表**（哪条连接被告知持有哪一版租约），不是 epoch 真相。
	// 撤销推送需要一个收件人，所以必须记住"谁在这条管子上"；写权判定则一律问 store。
	hostMu sync.Mutex
	hosts  map[string]map[*connState]hostBinding

	// presence 是**承载可观测**的两张登记表（`application/hub/units/boardunit`）：
	// `board.state` 的 hosts[]/frontends[]。它们只喂读面，不参与任何判定——
	// 读面坏掉不该影响写权、路由或推送（判据见 boardunit/presence.go 顶部三条纪律）。
	//
	// 搬走之前这里是 `presenceMu + hostPresence + frontends` 三格，混在本结构里。
	// 搬走的理由见 board-migration-plan.md §2.2：登记表是板侧聚合事实，传输层只该
	// 剩帧、监听、写超时与平台 IO。`server/presence.go` 只留零判据的转发名字。
	presence apphub.BoardPresence

	// shutdownMu 保护板级收工的状态（P2）：是否已在收尾、清零信号、兜底强杀记录。
	// 它们只决定"要不要再发一遍 drain"与"板该不该自己退出"，不参与写权判定。
	shutdownMu    sync.Mutex
	draining      bool
	hostsDrained  bool
	driverConns   int
	drainedAll    chan struct{}
	drainedOnce   sync.Once
	shutdownKills []shutdownKill

	// turnMu 保护 turn.on 的受理面：幂等表（client_msg_id → 回执）、受理序号、
	// 回合号与 drained 记录。它们都是**派生观察面**，不是权威状态。
	turnMu     sync.Mutex
	turns      map[string]turnEntry
	commandSeq uint64
	turnSeq    uint64
	drained    []drainedRecord
	lifecycle  []string
	// takeovers 是"崩溃接管"的追加记录（wi-p2-recover）：每次授予新一届租约
	// 时由 recoverAfterTakeover 写一条。它是**派生观察面**（不进任何判定），
	// 判据 1/2 从它取"两个 epoch 与时间差"的证据。
	takeovers []takeoverRecord

	// residency 是这个板上的**会话驻留事实**（`application/hub/units/sessionunit`，
	// W3 units 分包）：五条"不可淘汰"理由的记账、从盘上重建的 durable 身份、
	// 待批卡的线上投影、冷启动重建读数。
	//
	// 它的状态、锁与判据全在那个 unit 里，这里只持有句柄——搬走之前这三格是
	// `busyMu + busy/busyDurable/busyRestore`，混在本结构里。搬走的理由见
	// board-migration-plan.md §2.2：驻留判定是领域，传输层只该剩帧、监听、写超时。
	residency        apphub.SessionResidency
	settings         apphub.SettingsOwner
	dataDeleter      apphub.SessionDataDeleter
	statusLedger     apphub.SessionStatusLedger
	statusBroadcast  *statusBroadcast
	manageFrontends  bool
	frontendKiller   func(pid int) error
	frontends        map[*connState]frontendBinding
	closingFrontends map[*connState]struct{}

	// evictMu 串行化"判定 + 淘汰 + 唤醒记录"。它保证同一时刻只有一个 sweep
	// 在选受害者（两个请求同时选同一个会话会得到两次 drain）。
	evictMu   sync.Mutex
	evictions []EvictionRecord
	wakes     []WakeRecord

	// sweepTimerState 是定时收敛的运行态（wi-p4-gui-tray）：周期、停止信号与
	// 已扫描轮数。它与判定无关，所以与 evictMu 分开。
	sweepTimerState

	// telemetry 管理独立外挂监控子进程，telemetryMetrics 从事件流提取 TTFT / CacheHit。
	telemetry        *TelemetrySidecarManager
	telemetryMetrics *telemetryMetricsTracker
}

// hostBinding 是"这条连接被告知持有这一版租约"的路由项（来源只有 store 的授予结果）。
type hostBinding struct {
	upid       contracthub.UPID
	lastSeenAt time.Time
	projectID  string
	// parent 非 nil 表示这条连接是一个**子进程**（subsession）：它自己的写权仍在
	// 自己名下（`upid.SessionID` 就是它自己的会话），这一格只是"我是谁的子进程"的
	// 反向指针，供归属解析（hostlink.go 的 hostConnFor）在**同一张路由表**里命中。
	parent *subsessionParent
}

// subsessionParent 是子进程连接上的归属事实（m0 §6.5：归属解析只有一个入口族）。
//
// 为什么把指针挂在子进程**自己那一条**路由项上，而不是把连接再塞进
// `hosts[父会话]`：一个 conn 同时活在两个键下会立刻造出两处误判——
// 父宿主 register 时 `bindHost` 会把子进程当成"同会话的另一条连接"摘掉并推
// `lease_revoked`；`liveSessionIDs` 会因为一条子连接就把父会话算成"还挂着活宿主"。
type subsessionParent struct {
	sessionID  string // 父会话 ID（归属解析的键）
	parentUPID string // 父宿主 UPID 的 Key() 形态（原样留作审计）
	subID      string // 子进程在父会话下的稳定标识（= spawned 上报里的 sub_id）
}

// New 校验并装配服务端。调用方拿到后必须起 Serve（或直接丢弃并 Close）。
func New(opts Options) (*Server, error) {
	if opts.Index == nil {
		return nil, ErrNilIndex
	}
	if opts.Listener == nil {
		return nil, ErrNilListener
	}
	if opts.SessionResidency == nil {
		return nil, errors.New("hub/server: SessionResidency 为空")
	}
	if opts.BoardPresence == nil {
		return nil, errors.New("hub/server: BoardPresence 为空")
	}
	if opts.SubagentProjection == nil {
		return nil, errors.New("hub/server: SubagentProjection 为空")
	}
	if err := opts.Hub.Validate(); err != nil {
		return nil, fmt.Errorf("hub/server: hub 身份非法: %w", err)
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	opts.Limits = opts.Limits.Normalized()
	if opts.DrainTimeout <= 0 {
		opts.DrainTimeout = LeaseTTL
	}
	if opts.WakeTimeout <= 0 {
		opts.WakeTimeout = 20 * time.Second
	}
	if opts.WriteTimeout <= 0 {
		opts.WriteTimeout = DefaultWriteTimeout
	}
	if opts.HistoryWindow <= 0 {
		// 装配没给窗口时用契约里的出厂值（与 limits.history_window 出厂一致），
		// 不在 server 里另写一个数字。
		opts.HistoryWindow = contracthub.DefaultReadLimit
	}
	sweepCtx, sweepCancel := context.WithCancel(context.Background())
	s := &Server{
		opts:  opts,
		conns: make(map[io.Closer]struct{}),
		hosts: make(map[string]map[*connState]hostBinding),
		sweepTimerState: sweepTimerState{
			sweepStop:   make(chan struct{}),
			sweepCtx:    sweepCtx,
			sweepCancel: sweepCancel,
		},
	}
	s.residency = opts.SessionResidency
	s.settings = opts.Settings
	s.dataDeleter = opts.SessionDataDeleter
	s.statusLedger = opts.SessionStatus
	s.statusBroadcast = newStatusBroadcast(opts.StatusBroadcastInterval)
	s.manageFrontends = opts.ManageFrontendLifecycle
	s.frontendKiller = opts.FrontendKiller
	s.frontends = make(map[*connState]frontendBinding)
	s.closingFrontends = make(map[*connState]struct{})
	s.presence = opts.BoardPresence
	// 板级收工的清零信号（P2）：`--exit-when-drained` 等它，awaitDrained 宣布它。
	// 只有真正走过一次 board.shutdown 才会被关闭——空板子常驻是正常态。
	s.drainedAll = make(chan struct{})
	// busy 事实重建（wi-p4-busy-durable）：必须在服务端开始收帧**之前**做完，
	// 否则第一条 board.state 会看到"这个会话闲着"——而它其实还在等一笔审批。
	// 盘是真相：未结案的审批与作业从会话事件库里折回来
	// （实现在 application/hub/units/sessionunit 的 Restore）。
	s.residency.Restore(context.Background())
	s.telemetryMetrics = newTelemetryMetricsTracker()
	s.telemetry = NewTelemetrySidecarManager(
		opts.TelemetryBuiltinScript,
		opts.TelemetryPipe,
		s.telemetryTopology,
		s.publishTelemetrySample,
	)
	return s, nil
}

// Serve 是 accept 循环，阻塞到 Close。正常关闭返回 nil（不是错误）。
func (s *Server) Serve() error {
	// 空闲收敛的定时触发（wi-p4-gui-tray 补的 P3 缺口）：零请求时也要有决策点。
	// 起在 accept 之前——不然"板子起来了但没人连"的那段时间正好是不收敛的。
	s.startSweepTimer(s.opts.SweepInterval)
	for {
		conn, err := s.opts.Listener.Accept()
		if err != nil {
			if errors.Is(err, ErrListenerClosed) || s.isClosed() {
				s.wg.Wait()
				return nil
			}
			return fmt.Errorf("hub/server: accept: %w", err)
		}
		if !s.track(conn) {
			_ = conn.Close()
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer s.untrack(conn)
			s.serveConn(conn)
		}()
	}
}

// Close 停止监听、关掉在途连接并等它们退出。幂等。
//
// 顺序（每一段都有前提）：
//  1. 置 closed：新的 Accept 与新的推送循环都不再开始（两者在同一把锁下判定）；
//  2. **先停所有推送循环**（只发信号：关订阅 + 取消）——监听端一关就不该再有帧
//     从一条"板子已经声明关闭"的连接上出去；
//  3. 关监听端；
//  4. 关在途连接（也兜底卡在写帧上的推送循环）；
//  5. 等推送循环退出，再等在途连接退出——`Shutdown` 返回时订阅表必须已经归零。
func (s *Server) Close() error {
	var closeErr error
	s.closeOne.Do(func() {
		// 先停外挂监控子进程，防关闭后残留 Python 进程泄漏。
		if s.telemetry != nil {
			s.telemetry.Stop()
		}
		// 先停定时扫描：Shutdown 之后不该再有"该淘汰谁"的判定去 drain 宿主。
		// 它必须在等连接之前停——sweep 里的 drain/kill 会往连接上写帧。
		s.stopSweepTimer()
		s.statusBroadcast.stop()
		if s.statusLedger != nil {
			// 串行落表的最后一次机会：状态事实是可选事实，落不下去不阻塞关闭，
			// 但必须出声（下一次 Load 会从最后一条成功落盘的记录开始）。
			if err := s.statusLedger.Flush(); err != nil {
				s.logf("status ledger flush on close failed: %v", err)
			}
		}
		s.mu.Lock()
		s.closed = true
		pending := make([]io.Closer, 0, len(s.conns))
		for conn := range s.conns {
			pending = append(pending, conn)
		}
		s.mu.Unlock()
		s.stopAllPushes()
		if err := s.opts.Listener.Close(); err != nil {
			closeErr = err
		}
		for _, conn := range pending {
			_ = conn.Close()
		}
		s.pushWG.Wait()
		s.wg.Wait()
	})
	return closeErr
}

func (s *Server) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *Server) track(conn io.ReadWriteCloser) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.conns[conn] = struct{}{}
	return true
}

func (s *Server) untrack(conn io.ReadWriteCloser) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.conns, conn)
}

// connState 是一条连接上的握手状态与推送状态。
//
// hello 一位决定"这条连接是谁"，推送三项决定"这条连接上有没有观察者"。
// 推送字段由两条协程读写（连接读循环处理 register/unregister，推送循环取帧），
// 所以统一由 pushMu 保护。
type connState struct {
	hello *helloParams
	// driverCounted is protected by Server.shutdownMu. A connection starts as a
	// driver and is removed from the count when it registers as a host.
	driverCounted   bool
	closeAfterReply bool
	frontendID      string
	frontendPID     int
	frontendKind    string
	// writer 是本连接的写口（回执 + 板 → 宿主的主动推送；FrameWriter 自带互斥，
	// 所以在别的 goroutine 里推 lease_revoked / event 不会把回执帧劈开）。
	writer *contracthub.FrameWriter
	// conn 是底层句柄：推送写失败要靠它断开连接（写不进去的连接不能继续当观察者）。
	conn io.Closer

	pushMu sync.Mutex
	// pendingSubscription 是"回执还没写成功"的订阅（见 startPendingPush）。
	pendingSubscription *apphub.Subscription
	// pushSubscription / pushObserverID / pushCancel / pushDone 是正在喂这条连接的订阅。
	pushSubscription *apphub.Subscription
	pushObserverID   string
	pushCancel       context.CancelFunc
	pushDone         chan struct{}
}

// observerState 返回这条连接上的观察者（"" = 没有）以及"是否有挂起的注册"。
func (c *connState) observerState() (string, bool) {
	if c == nil {
		return "", false
	}
	c.pushMu.Lock()
	defer c.pushMu.Unlock()
	return c.pushObserverID, c.pendingSubscription != nil
}

// setPendingSubscription 挂起一个刚登记好的订阅（回执出线后才起循环）。
func (c *connState) setPendingSubscription(subscription *apphub.Subscription) {
	c.pushMu.Lock()
	c.pendingSubscription = subscription
	c.pushMu.Unlock()
}

// clearPush 清掉推送运行态（推送循环自退场时调用）。
//
// owner 是调用方那条推送循环持有的订阅：只有它仍是当前订阅时才清。同一条
// 连接可以"注销旧观察者 → 立即注册新观察者"（GUI 切会话），旧循环的延迟
// 退场不得把新观察者的 pushSubscription/pushObserverID 抹掉——否则新观察者
// 后续 observer.unregister 会被判成「不在本连接名下」并恢复本地身份，
// 下一次 observer.register 就撞 ErrObserverTaken，事件通道永久停在死流。
func (c *connState) clearPush(owner *apphub.Subscription) bool {
	if c == nil {
		return false
	}
	c.pushMu.Lock()
	defer c.pushMu.Unlock()
	if owner != nil && c.pushSubscription != owner {
		return false
	}
	c.pushSubscription = nil
	c.pushObserverID = ""
	c.pushCancel = nil
	c.pushDone = nil
	return true
}

// hostConnState 返回 nil 安全的连接身份（处理器拿不到连接时按"无路由"处理）。
func hostConnState(conn *connState) *connState { return conn }

func (s *Server) serveConn(conn io.ReadWriteCloser) {
	defer conn.Close()
	// 读写分用两份句柄：推送循环与回执会在两条协程上写同一侧，
	// Windows 上"同一 poll.FD 上并发读+写"是数据竞争（见 internal/hubwire）。
	readSide, writeSide, writeExtra, splitErr := SplitDuplex(conn)
	if splitErr != nil {
		s.logf("connection: 读写句柄拆分失败（回执与推送共用同一份句柄）: %v", splitErr)
		readSide, writeSide, writeExtra = conn, conn, nil
	}
	if writeExtra != nil {
		defer func() { _ = writeExtra.Close() }()
	}
	reader := contracthub.NewFrameReader(readSide)
	// 写侧统一套上"每次写都有上界"（wi-p3-backpressure）：回执、host.* 下行命令与
	// 观察者推送共用这一份写口，所以上界只有一处、也只可能漏一处。
	if !SupportsWriteDeadline(writeSide) {
		s.logf("connection: 写侧 %T 不支持写截止时间——这条连接上的写没有上界", writeSide)
	}
	writer := contracthub.NewFrameWriter(newBoundedWriter(writeSide, s.opts.WriteTimeout,
		func(err error) {
			s.logf("connection: 设写截止时间失败（%v）——这条连接上的写暂时没有上界", err)
		}))
	state := &connState{writer: writer, conn: conn}
	defer s.detachDriverConn(state)
	// 连接结束：摘路由；对"不再有任何绑定"的会话主动释放租约（v24，RC-2）。
	// 静默放权会造双写的那条老路靠 fencing 关死：释放后旧宿主继续写必然
	// EPOCH_STALE（fenceWrite 现场读 store），租约只是活性记账不是归属真相
	// （论证见 lease.go dropHost 注释）；不释放的代价是接管要干等 TTL。
	defer s.dropHost(state)
	// 连接结束（EOF / 写错 / 被 Shutdown 打断）必须关掉订阅：残留观察者会让板
	// 一直往一个没人读的队列里丢事件，而且观察者表会永远不归零。
	defer s.signalPushStop(state)
	connCtx, cancelConn := context.WithCancel(context.Background())
	var asyncWG sync.WaitGroup
	defer asyncWG.Wait()
	defer cancelConn()
	for {
		frame, err := reader.ReadFrame()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return
			}
			if !isDecodeError(err) {
				// 连接级错误（对端断开、句柄被取消、管道坏掉）：这条连接到此为止。
				// 不回帧——把「连接没了」当成「帧不合法」会让循环原地打转，永远退不出去。
				s.logf("connection ended: %v", err)
				return
			}
			protocol, fatal := decodeFailure(err)
			errFrame := contracthub.NewErrorFrame("", protocol)
			if writeErr := writer.WriteFrame(errFrame); writeErr != nil {
				s.logWriteFailure("reply", "", errFrame, writeErr)
				return
			}
			s.logf("reject frame: %s", protocol.Error())
			if fatal {
				return
			}
			continue
		}
		if !frame.IsRequest() {
			// 唯一的例外：**宿主连接**上的回执帧是 host.invoke 的答案（v8）。
			// 先按 id 交给等它的调用方；交不出去才走下面的拒绝——两种连接的语义不混，
			// 驱动连接上收到回执仍然算把方向搞反了。
			if sessionID, _, _ := s.hostOrigin(state); sessionID != "" && s.resolveHostCall(frame) {
				continue
			}
			// 板不吃回执：收到 result/error 帧说明对端把我们当服务端用混了。
			errFrame := contracthub.NewErrorFrame(frame.ID,
				protocolError(LocalCodeBadFrame, "板只接受命令帧（有 method 的帧）",
					"检查驱动侧的帧构造；回执方向只有 板 → 驱动"))
			if writeErr := writer.WriteFrame(errFrame); writeErr != nil {
				s.logWriteFailure("reply", "", errFrame, writeErr)
				return
			}
			continue
		}
		// 含 Wake（拉起宿主并等注册）的方法放到独立协程中执行，防止阻塞同一连接上的
		// host.event.publish / host.heartbeat / host.append 读帧循环。
		if isAsyncWakeMethod(frame.Method) && state.hello != nil {
			f := frame
			asyncWG.Add(1)
			go func() {
				defer asyncWG.Done()
				_ = s.dispatchAndReply(connCtx, state, writer, f)
			}()
			continue
		}
		if shouldClose := s.dispatchAndReply(connCtx, state, writer, frame); shouldClose {
			return
		}
	}
}

func isAsyncWakeMethod(method string) bool {
	return method == contracthub.MethodTurnOn || method == contracthub.MethodSessionResume
}

func (s *Server) dispatchAndReply(ctx context.Context, state *connState, writer *contracthub.FrameWriter, frame contracthub.Frame) bool {
	result, protocol, fatal := s.dispatchWithContext(ctx, state, frame)
	if protocol != nil {
		errFrame := contracthub.NewErrorFrame(frame.ID, protocol)
		if err := writer.WriteFrame(errFrame); err != nil {
			s.logWriteFailure("reply", frame.Method, errFrame, err)
			return true
		}
		return fatal
	}
	reply, err := contracthub.NewResultFrame(frame.ID, result)
	if err != nil {
		errFrame := contracthub.NewErrorFrame(frame.ID,
			protocolError(LocalCodeBadFrame, err.Error(), "回执编码失败是本进程 bug，请上报"))
		if writeErr := writer.WriteFrame(errFrame); writeErr != nil {
			s.logWriteFailure("reply", frame.Method, errFrame, writeErr)
		}
		return true
	}
	if err := writer.WriteFrame(reply); err != nil {
		// 分类 + method + 字节数：帧超限（回执太大）与对端断开是两种现场事实，
		// 混成一句会让"该改契约"看起来像"连接坏了"（见 write_failure.go）。
		s.logWriteFailure("reply", frame.Method, reply, err)
		return true
	}
	if closeAfterReply, _ := s.takeCloseAfterReply(state); closeAfterReply {
		s.closeFrontendConn(state, "frontend.close")
		return true
	}
	// 回执已经出线，才轮到推送循环开工（observer.register 的挂起订阅在这里起）。
	// 顺序反了就会让 synced 抢在 register 回执前面到达驱动。
	s.startPendingPush(state)
	return false
}

// dispatch 是「方法名 → 处理器」的唯一入口。三个出口互斥：
// result 成功、protocol 显式拒绝、fatal 要求关连接。
func (s *Server) dispatch(state *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError, bool) {
	return s.dispatchWithContext(context.Background(), state, frame)
}

func (s *Server) dispatchWithContext(ctx context.Context, state *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError, bool) {
	if frame.Method == contracthub.MethodHello {
		result, err := s.handleHello(state, frame)
		if err != nil {
			// 身份/版本不符是致命：后面的帧不该再被这条连接解释。
			return nil, err, true
		}
		return result, nil, false
	}
	if state.hello == nil {
		// 「先 hello」不是形式主义：没有 install_id 就分不清这是谁的驱动。
		return nil, protocolError(contracthub.ErrCodeHubMismatch,
			"第一条帧必须是 hello（缺少 install_id 与 expected_hub）",
			"按实施规格 §3 的握手顺序：先 hello，再发命令"), true
	}
	handler, ok := methodHandlers[frame.Method]
	if !ok {
		return nil, protocolError(LocalCodeMethodNotImplemented,
			fmt.Sprintf("方法 %q 在本里程碑未实现", frame.Method),
			notImplementedRemedy(frame.Method)), false
	}
	// LRU 收尾（wi-p3-lru）：驱动每次开口都是一个**决策点**，在容量超限时顺手把
	// 最久未活动的非 busy 宿主收掉。运行中会话不占 LRU 容量；这里只读
	// LastActiveAt 做判定、不写它，所以"每秒轮询 session.list"不算活动。
	if sweepTrigger(frame.Method) {
		s.sweep(ctx)
	}
	result, err := handler(ctx, s, hostConnState(state), frame)
	if err != nil {
		return nil, err, false
	}
	return result, nil, false
}

func (s *Server) logf(format string, args ...any) {
	if s.opts.Out == nil {
		return
	}
	fmt.Fprintf(s.opts.Out, "[hub] "+format+"\n", args...)
}

// protocolError 构造一个协议错误对象；code 允许是本地拒绝码（不走 NewProtocolError
// 的 13 码断言，因为那不是协议码）。
func protocolError(code, message, remedy string) *contracthub.ProtocolError {
	if contracthub.IsKnownErrorCode(code) {
		return contracthub.NewProtocolError(code, message).WithRemedy(remedy)
	}
	return &contracthub.ProtocolError{Code: code, Message: message, Remedy: remedy}
}

// isDecodeError 判断错误是「这一行不是合法帧」还是「这条连接没了」。
//
// 这条分界决定连接是回错后继续、还是悄悄结束。分错的两种后果都很糟：
// 把断线当坏帧 → 循环里原地回错（本机实测过，Close 之后永不退出）；
// 把坏帧当断线 → 驱动只看到 EOF，查不出自己发错了什么。
func isDecodeError(err error) bool {
	var unknown *contracthub.UnknownMethodError
	if errors.As(err, &unknown) {
		return true
	}
	for _, sentinel := range []error{
		contracthub.ErrEmptyFrame,
		contracthub.ErrVersionMismatch,
		contracthub.ErrFrameTooLarge,
		contracthub.ErrMissingMethod,
	} {
		if errors.Is(err, sentinel) {
			return true
		}
	}
	var syntax *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	return errors.As(err, &syntax) || errors.As(err, &typeErr)
}

// decodeFailure 把「这一行不是合法帧」映射成「回给对端什么」+「要不要关连接」。
//
// 关连接的标准只有一条：**这一行之后还能不能继续按 JSONL 分帧**。版本不符与帧
// 超限会把两边对「一行是多少」的理解拉歪，继续读下去只会产生误判。
func decodeFailure(err error) (*contracthub.ProtocolError, bool) {
	var unknown *contracthub.UnknownMethodError
	switch {
	case errors.As(err, &unknown):
		return unknown.ProtocolError(), false
	case errors.Is(err, contracthub.ErrVersionMismatch):
		return protocolError(contracthub.ErrCodeVersionUnsupported, err.Error(),
			"两端协议版本必须逐字相等（contract/hub.ProtoVersion）；升级驱动而不是降级板"), true
	case errors.Is(err, contracthub.ErrFrameTooLarge):
		return protocolError(LocalCodeFrameTooLarge, err.Error(),
			"一帧上限 4MiB；大对象请走 artifact，不要塞进帧"), true
	case errors.Is(err, contracthub.ErrEmptyFrame):
		return protocolError(LocalCodeBadFrame, "空行不是帧", "JSONL：一行一帧，不要发空行"), false
	default:
		return protocolError(LocalCodeBadFrame, err.Error(),
			"一行必须是一个 JSON 对象；检查编码与换行"), false
	}
}

func notImplementedRemedy(method string) string {
	switch {
	case strings.HasPrefix(method, "host."):
		return "宿主面随 P2（wi-p2-host）接线；当前板只回答索引类方法"
	case method == contracthub.MethodTurnOn || method == contracthub.MethodTurnOff ||
		method == contracthub.MethodInteractionAnswer:
		return "回合驱动需要宿主与租约：随 P2（wi-p2-host）接线"
	case method == contracthub.MethodSessionResume || method == contracthub.MethodSessionEvict ||
		method == contracthub.MethodSessionPin || method == contracthub.MethodSessionUnpin:
		return "唤醒/淘汰/固定需要 LRU 与租约：随 P3（wi-p3-lru）/ wi-p1-lease 接线"
	}
	return "该方法在契约方法表内但本里程碑未实现；不要重试，按 remedy 找对应工作项"
}

// helloParams 是驱动第一条帧的参数。
//
// ExpectedHub 是「我以为我连的是谁」：五段逐一比对，任何一段不符都显式拒绝——
// 认错板子比连不上更危险（命令会落到别人的会话上）。
type helloParams struct {
	InstallID   string               `json:"install_id"`
	ExpectedHub *contracthub.HubUPID `json:"expected_hub,omitempty"`
	DriverID    string               `json:"driver_id,omitempty"`
	Kind        string               `json:"kind,omitempty"`
	PID         int                  `json:"pid,omitempty"`
}

// 握手失败判据（Go 侧）。
var (
	ErrMissingInstallID = errors.New("hub/server: hello 缺少 install_id")
	ErrInstallMismatch  = errors.New("hub/server: hello 的 install_id 与本板不一致")
)

// helloResult 是握手回执：让驱动不必再猜板子的身份与方法面。
type helloResult struct {
	Hub          contracthub.HubUPID `json:"hub"`
	ProtoVersion int                 `json:"proto_version"`
	ServerTime   string              `json:"server_time"`
	// Implemented 是本里程碑真的会执行的方法名（其余契约方法都回
	// METHOD_NOT_IMPLEMENTED，驱动可以据此在 UI 上提前灰掉）。
	Implemented []string `json:"implemented"`
	// Features 是里程碑坐标，便于运维一眼看出这是哪一版的板子。
	Features map[string]string `json:"features"`
	// BuildID 是本板二进制的构建标识（P3）：`seelex-hub@<version>+proto<N>`。
	//
	// 为什么必须出现在握手回执里：混跑两代产物时，"该升哪个产物"这个问题的答案
	// 在**协议版本相同**的情况下是看不出来的（同版本、不同构建）。启动壳据此做
	// 兼容矩阵校验并在不兼容时点名该升谁（`boot/residency.go` 的 checkHubCompat）。
	BuildID string `json:"build_id,omitempty"`
}

func (s *Server) handleHello(state *connState, frame contracthub.Frame) (*helloResult, *contracthub.ProtocolError) {
	var params helloParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(contracthub.ErrCodeHubMismatch, "hello 参数无法解析: "+err.Error(),
			"hello 需要 {install_id, expected_hub?}；先查驱动侧的帧编码")
	}
	installID := strings.TrimSpace(params.InstallID)
	if installID == "" {
		return nil, protocolError(contracthub.ErrCodeHubMismatch, ErrMissingInstallID.Error(),
			"install_id 由 stateDir 派生（boot.DeriveInstallID）；驱动必须带同一个值")
	}
	if installID != s.opts.Hub.InstallID {
		return nil, protocolError(contracthub.ErrCodeHubMismatch,
			fmt.Sprintf("install_id=%q 与本板 %q 不一致（%v）", installID, s.opts.Hub.InstallID, ErrInstallMismatch),
			"你连到了别的安装的 hub；重读 <stateDir>/hub.endpoint.json 再连")
	}
	if expected := params.ExpectedHub; expected != nil {
		if expected.ProtoVersion != 0 && expected.ProtoVersion != s.opts.Hub.ProtoVersion {
			return nil, protocolError(contracthub.ErrCodeVersionUnsupported,
				fmt.Sprintf("expected_hub.proto_version=%d，本板=%d",
					expected.ProtoVersion, s.opts.Hub.ProtoVersion),
				"协议版本只升不降：升级驱动，或换用匹配版本的板子")
		}
		if mismatch := hubMismatch(*expected, s.opts.Hub); mismatch != "" {
			return nil, protocolError(contracthub.ErrCodeHubMismatch, mismatch,
				"重读 <stateDir>/hub.endpoint.json（板子可能已经重启，pid/started_at 会变）")
		}
	}
	state.hello = &params
	s.attachDriverConn(state, params)
	features := map[string]string{
		"milestone": "P1",
		"workitem":  "wi-p1-index",
		"push":      "wi-p1-push-rpc",
		"lease_rpc": "wi-p1-lease",
		// reindex 是运维面的一眼判据：这块板的会话列表是不是从盘上重建来的。
		"reindex": "wi-p3-reindex",
		// backpressure 同理：写超时上界值（"0" 表示没上界，属装配缺陷）。
		"backpressure":  "wi-p3-backpressure",
		"write_timeout": s.opts.WriteTimeout.String(),
		// read_api（wi-p4-driver-read，ProtoVersion=2）：驱动读面走哪条路。
		//   - "wi-p4-driver-read" = 进程内注入的只读端口（测试/装配方）；
		//   - "host.invoke" = W4 的宿主隧道（生产默认：执行体在 sessiond）。
		// 两种都算已接线；**真正能不能读到**还取决于那个会话有没有已注册宿主
		// （没有 → HOST_UNREACHABLE）。这里如实报"路由"，不冒充"一定能读到"。
		"read_api": func() string {
			if s.opts.Reads != nil {
				return "wi-p4-driver-read"
			}
			return "host.invoke"
		}(),
		"history_window": strconv.Itoa(s.opts.HistoryWindow),
	}
	// push_assembled 让运维一眼分清"这块板不会推"与"这块板没装配扇出器"：
	// 两者在线上都表现为 observer.register 失败，但成因完全不同。
	if s.opts.Push != nil {
		features["push_assembled"] = "yes"
	} else {
		features["push_assembled"] = "no"
	}
	return &helloResult{
		Hub:          s.opts.Hub,
		ProtoVersion: s.opts.Hub.ProtoVersion,
		ServerTime:   s.opts.Now().UTC().Format(time.RFC3339Nano),
		Implemented:  ImplementedMethods(),
		Features:     features,
		BuildID:      s.opts.BuildID,
	}, nil
}

// hubMismatch 逐段比较「我以为的板子」与「真实的板子」，返回第一处不符的人话描述。
// 空串 = 一致。故意逐段报，而不是只说「不一致」：运维要能一眼看出是重启过还是
// 连错安装。
func hubMismatch(expected, actual contracthub.HubUPID) string {
	switch {
	case expected.InstallID != "" && expected.InstallID != actual.InstallID:
		return fmt.Sprintf("install_id 不符：expected=%q actual=%q", expected.InstallID, actual.InstallID)
	case expected.PID != 0 && expected.PID != actual.PID:
		return fmt.Sprintf("pid 不符：expected=%d actual=%d", expected.PID, actual.PID)
	case !expected.StartedAt.IsZero() && !expected.StartedAt.Equal(actual.StartedAt):
		return fmt.Sprintf("started_at 不符：expected=%s actual=%s",
			expected.StartedAt.UTC().Format(time.RFC3339Nano),
			actual.StartedAt.UTC().Format(time.RFC3339Nano))
	case expected.BootID != "" && expected.BootID != actual.BootID:
		return fmt.Sprintf("boot_id 不符：expected=%q actual=%q", expected.BootID, actual.BootID)
	}
	return ""
}
