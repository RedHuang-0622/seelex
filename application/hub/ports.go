// Package hub 是控制板（seelex-hub）的应用层端口面：会话索引、写权仲裁、
// 观察者登记、会话→宿主路由。
//
// 本包在 P0 只交付**端口接口 + 内存实现骨架**：不做业务逻辑（淘汰策略、
// 事件扇出、epoch 持久化分别在 P1/P3 与 wi-p0-lease 落地）。骨架的用途是
// 让驱动/宿主侧的用例先能对着接口写，且内存实现的语义与将来的持久实现一致：
//   - 冲突显式失败并交出当前持有者，不静默排队；
//   - 旧 epoch 一律拒绝（fencing）；
//   - 索引与观察者表是派生数据，可从 store 重建。
//
// 依赖方向：application/hub → contract/hub（只依赖契约，不依赖 backend/）。
package hub

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// 端口级失败判据。它们与 contract/hub 的协议错误码是两套东西：
// 端口回答"这次调用为什么失败"，协议码回答"回给对端的 error.code 是什么"；
// P1 的 RPC 层负责把前者映射到后者（LEASE_HELD / EPOCH_STALE / SESSION_NOT_FOUND …）。
var (
	ErrSessionNotFound = errors.New("hub: session not found")
	// ErrSessionDataNotFound 表示索引所指会话尚无持久数据（典型为 index-only
	// 草稿）。它与 ErrSessionNotFound 不同：会话身份存在，只是数据门禁为空，
	// 删除流程应继续移除索引行。
	ErrSessionDataNotFound = errors.New("hub: session has no persisted data")
	ErrLeaseHeld           = errors.New("hub: lease held by another upid")
	ErrLeaseStale          = errors.New("hub: lease epoch is stale")
	ErrLeaseNotFound       = errors.New("hub: no lease for session")
	ErrObserverNotFound    = errors.New("hub: observer not found")
	ErrObserverExists      = errors.New("hub: observer already registered")
	ErrHostNotBound        = errors.New("hub: session has no bound host")
	ErrHostConflict        = errors.New("hub: session already bound to another upid")
)

// SessionIndex 是控制板里的会话索引（派生数据：与 store 不一致时以 store 为准）。
//
// 实现方必须：Put 前跑 SessionEntry.Validate；返回副本（不得把内部切片交出去）；
// List 给出稳定顺序（按 SessionID）。
type SessionIndex interface {
	Put(ctx context.Context, entry contracthub.SessionEntry) error
	Get(ctx context.Context, sessionID string) (contracthub.SessionEntry, error)
	Remove(ctx context.Context, sessionID string) error
	List(ctx context.Context) ([]contracthub.SessionEntry, error)
}

// SessionWorkspaceBinder 是「会话 → 工作区归属」的窄写/读端口（M1）。
// hub 网关只通过该端口读写绑定表，不 import store 具体类型。
type SessionWorkspaceBinder interface {
	BindSessionWorkspace(ctx context.Context, sessionID, workspaceID string) error
	SessionWorkspace(ctx context.Context, sessionID string) (workspaceID string, ok bool)
}

// LeaseArbiter 是每会话写权的仲裁端口（决策 D9/D12）。
//
// 语义要求：
//   - Acquire 成功 = 该 UPID 是唯一写者；冲突时**返回当前持有者**并报 ErrLeaseHeld，
//     因为驱动要能告诉用户"谁在写"；
//   - 旧 epoch 申请（含过期后复活）一律 ErrLeaseStale，绝不覆盖；
//   - 同一 UPID 重复 Acquire 视为幂等续约，不报冲突；
//   - epoch 的持久化与单调上浮由 store 侧实现（wi-p0-lease），本端口不代管。
//
// 存储侧实现是 `store.LeaseArbiter`（`store/lease_epoch_arbiter.go`，epoch 行在
// `store/lease_epoch.go`）；端口与实现的形状一致性由 `store/lease_epoch_test.go`
// 里的编译期断言反钉（`var _ hub.LeaseArbiter = (*store.LeaseArbiter)(nil)`），
// 本包因此不需要 import store（依赖方向仍是 application → contract）。
type LeaseArbiter interface {
	Acquire(ctx context.Context, candidate contracthub.Lease) (contracthub.Lease, error)
	Renew(ctx context.Context, upid contracthub.UPID, expiresAt time.Time) (contracthub.Lease, error)
	Release(ctx context.Context, upid contracthub.UPID) error
	Current(ctx context.Context, sessionID string) (contracthub.Lease, error)
}

// ObserverRegistry 是驱动观察者登记表（决策 D15：观察者模式，禁止轮询）。
//
// Ack 的语义是"推进游标"，因此只允许前进：乱序到达的旧 seq 不得把游标退回去。
type ObserverRegistry interface {
	Register(ctx context.Context, observation contracthub.Observation) error
	Get(ctx context.Context, observerID string) (contracthub.Observation, error)
	Ack(ctx context.Context, observerID string, cursors map[string]uint64) (contracthub.Observation, error)
	Unregister(ctx context.Context, observerID string) error
	List(ctx context.Context) ([]contracthub.Observation, error)
}

// LaunchRequest 是"拉起一个会话宿主"的请求（P3 唤醒，D13/§5）。
//
// 只带会话坐标：数据根、管道、stateDir 由装配方（启动器）自己持有——
// 板子每唤醒一次就重述一遍路径，迟早会出现"两个地方各写半个路径"的漂移。
type LaunchRequest struct {
	// SessionID 是这次要拉起宿主的会话。
	SessionID string `json:"session_id"`
	// Reason 是人读的来由（turn_on / session_resume / 崩溃接管…），进日志与回执。
	Reason string `json:"reason,omitempty"`
	// WorkspaceID 是该会话在绑定表里的项目归属（M3）：随启动参数带进 sessiond，
	// 使宿主写作用域在启动瞬间对齐归属（I4），无需运行期 IPC 改绑定。
	WorkspaceID string `json:"workspace_id,omitempty"`
	// IsSubsession 表示这一行是下级会话：宿主必须以 --role=subsession 起（B3）。
	IsSubsession bool `json:"is_subsession,omitempty"`
	// Parents 是下级的溯源（上级会话 ID，升序去重）；subsession 启动参数与首个档案写入的
	// 依据。空 = 顶层会话。
	Parents []string `json:"parents,omitempty"`
	// ParentUPID 是主上级宿主的 UPID Key（`<sid>|e<epoch>|p<pid>|<started_at>`）。
	// 下级会话的 sessiond 仍以它为父身份（SubID 派生与进度归属都靠它）；hub 在拉起前
	// 已按图把上级叫齐，所以这一刻主上级一定在线。
	ParentUPID string `json:"parent_upid,omitempty"`
	// ChildLaunch 是档案里的启动信息（kind / profile / tools_policy / workspace / persistence），
	// 由 hub 从下级的 guide 读出，随启动 spec 交给宿主（B3）。
	ChildLaunch *dto.SessionLaunch `json:"child_launch,omitempty"`
	// WorkerRole 是 Dot 派工 Worker 的生效 Agent Profile id（空 = 普通顶层会话）。
	// 由 hub 从派工账本反查后随启动请求交给 launcher；launcher 按该 profile 生成
	// 顶层 Worker spec，使 Worker 以角色装配面（提示词/插件/工具策略）运行。
	WorkerRole string `json:"worker_role,omitempty"`
	// WorkerPlugin 是 Dot 派工 Worker 的生效插件名（由账本反查，空账本旧值已按
	// default 生效）；launcher 以 [plugin] 覆盖 profile.plugins 并写入 worker spec。
	WorkerPlugin string `json:"worker_plugin,omitempty"`
}

// HostLauncher 是"把 seelex-sessiond 拉起来"的端口。
//
// 语义要求：**Launch 返回只表示进程已经起（或已被提交给操作系统）**，不表示
// 宿主已经注册成功——注册是宿主自己的事（host.register 拿租约），板子据
// 路由表判断"真的活了吗"。因此唤醒方必须再看一次 HostDirectory，绝不能把
// Launch 成功当成"会话已可用"（那正是把"受理"当"已开始"的老毛病）。
//
// nil = 不能唤醒（本进程不知道 sessiond 在哪）：此时对已淘汰会话的 turn.on
// 必须显式回 HOST_UNREACHABLE 并给"怎么拉起"的下一步，不许静默受理。
type HostLauncher interface {
	Launch(ctx context.Context, request LaunchRequest) error
}

// HostDirectory 是"会话 → 当前宿主 UPID"的路由表。
//
// 同一会话只能绑一个 UPID；换宿主必须先 Unbind（接管在 P2 由 epoch+1 完成）。
type HostDirectory interface {
	Bind(ctx context.Context, upid contracthub.UPID) error
	Unbind(ctx context.Context, upid contracthub.UPID) error
	Lookup(ctx context.Context, sessionID string) (contracthub.UPID, error)
	List(ctx context.Context) ([]contracthub.UPID, error)
}

// SessionContent 是一次会话只读的结果（板的读面事实）。
//
// 这里的字段是**线上形状需要的最小集**：驱动要渲染行、要翻页坐标、要知道是否
// 到头。进程内视图状态（选中项、草稿、锁、取消函数）不上线。
//
// 它同时是 `host.invoke` 上两个单元读方法（`session.snapshot` / `session.history`）
// 的**回执形状**（W4）：板与宿主两端都用这一个类型 + 这一套 json 标签，于是
// "宿主回什么"与"板解什么"没有第二份声明可以漂开（见 reads_invoke.go）。
type SessionContent struct {
	SessionID string `json:"session_id"`
	// Title / State 来自索引行（派生数据）；与存储冲突时以 store 为准，
	// 但那是读端的事——板子报告它索引里的事实。
	Title string `json:"title,omitempty"`
	// WindowSize 是这块板的窗口口径（limits.history_window）。
	//
	// 隧道回执里它恒为 0：窗口口径只有一处（服务端 `Options.HistoryWindow`），
	// 宿主不该替板算一次（那是第二份口径）。
	WindowSize int `json:"window_size,omitempty"`
	// Limit 是这次实际取的条数（<= WindowSize）。
	Limit int `json:"limit"`
	// Rows 按 RowSeq 升序。
	Rows []contracthub.ConversationRow `json:"rows"`
	// HasMore 表示最老一行之前还有行；SeamFound 表示请求的 before_seq 存在。
	HasMore   bool `json:"has_more"`
	SeamFound bool `json:"seam_found"`
	// View is the sessiond-owned, session-scoped frontend snapshot. The board
	// treats it as opaque JSON: the hub catalog remains the only owner of
	// cross-session list membership, while runtime/task/conversation detail is
	// produced by the sessiond that owns this session.
	View json.RawMessage `json:"view,omitempty"`
}

// SessionReads 是会话内容的只读端口（owner：**数据根的存储读面**）。
//
// 谁实现它（W4）：默认实现是板侧的**宿主隧道**（`application/hub/server/host_reads.go`），
// 真正的执行体在 sessiond（`boot/sessiond_reads.go` 的 SessionReadInvocations）——
// 板只做「查归属 → 转发 → 翻译」，自己不再持有数据根的读句柄（C6）。
// 注入实现只用于测试/装配方。
//
// 语义要求（判据在 server 侧测试里）：
//   - Snapshot 取**最新** limit 行，按 RowSeq 升序；
//   - History 取"以 before_seq 为最后一行"的一页（**含接缝行**），
//     before_seq=0 表示最新一页；相邻两页因此必然重叠 >=1 行；
//   - 会话不存在返回 ErrSessionNotFound（映射 SESSION_NOT_FOUND）；
//   - 不许在端口里改窗口语义：limit 已由调用方按 NormalizeReadLimit 收敛。
type SessionReads interface {
	Snapshot(ctx context.Context, sessionID string, limit int) (SessionContent, error)
	History(ctx context.Context, sessionID string, beforeSeq uint64, limit int) (SessionContent, error)
}

// SessionInputIndexReader 是会话内全量用户输入索引的可选读面。
//
// 独立于 SessionReads：它读的是 application 层的"全量输入索引"投影，不是
// 数据根的一页内容；把它塞进 SessionReads 会迫使所有会话页 fake 实现一个
// 它们并不拥有的能力。板侧缺这个端口时显式回 METHOD_NOT_IMPLEMENTED，不回
// 空索引冒充"这个会话没有用户输入"。
type SessionInputIndexReader interface {
	InputIndex(ctx context.Context, sessionID string) (protocol.SessionInputIndex, error)
}

// SessionEventReader is the optional durable recovery reader. Implementations
// read the owning sessiond's transcript store; the hub never persists a second
// event history.
type SessionEventReader interface {
	Events(ctx context.Context, sessionID string, afterSeq uint64, limit int, kinds []string) (contracthub.SessionEventsResult, error)
}

// EditForker owns the board-side half of session.edit_and_fork. The parent
// sessiond resolves and validates the edit, but only the board may create the
// child session because D11 forbids a sessiond from writing a different
// session ID. The implementation materializes the child in the board's
// unrestricted store scope and binds it to the parent's workspace.
type EditForker interface {
	CreateFork(ctx context.Context, parentSessionID, childSessionID string, request protocol.ForkRequest) error
	DeleteFork(ctx context.Context, childSessionID string) error
}

// SessionDataDeleter 是 hub 直接删除会话持久数据的窄端口（B-删除改设计）：
// 删除休眠会话**不得唤醒 sessiond**——为一个删除拉起整个宿主进程是凭空的
// 性能热点。实现方（组合根）持有 store 的 Router 与工作区绑定，负责按
// project 作用域删掉会话目录。运行中会话仍路由给宿主自己清理（它持有
// 进程内视图/工作区状态），hub 随后淘汰该宿主进程。
type SessionDataDeleter interface {
	DeleteSessionData(ctx context.Context, sessionID string) error
}

// SessionTopology 是会话指针图两侧落盘数据的窄端口（docs/arch/session-lineage.md）。
//
// 图索引（session_graph.go）只经这个端口读「上级的拓扑表」与「下级的溯源」，不认识
// 存储布局。实现是 store/sessiontopology，在 boot/hubapp 装配处注入；本包因此不
// import store，端口上的值都用 contract/dto 的跨层形状，实现靠结构满足。
//
// 语义要求：
//   - ListTopo 给出一个上级会话拓扑表里的全部指针行（含已结束的），按 ChildID 升序；
//     在册与否由实现按指针核的状态词表判定成 Active，本包不比对状态字符串；
//   - ReadProvenance 给出下级档案里的上级清单（去重升序）与启动信息；
//   - 会话目录不存在一律报 dto.ErrSessionDirectoryNotFound（「没有东西可读」），
//     与存储故障区分开；
//   - 写法只有两个，且都只服务关闭级联（此时该上级的宿主已停）：WriteTopo 把指定的
//     指针行置 end，RemoveParent 从下级溯源里去掉一个上级。hub 不写任何别的东西。
type SessionTopology interface {
	ListTopo(ctx context.Context, sessionID string) ([]dto.SessionPointerEdge, error)
	ReadProvenance(ctx context.Context, sessionID string) (dto.SessionProvenance, error)
	WriteTopo(ctx context.Context, sessionID string, change dto.SessionTopologyChange) error
	RemoveParent(ctx context.Context, childID string, parentID string) error
}

// SessionMilestoneReader 读取上级会话拓扑表里的里程碑定义（供 subagent_list 附带标题与依赖）。
type SessionMilestoneReader interface {
	ListMilestones(ctx context.Context, sessionID string) ([]dto.SessionMilestone, error)
}

// ErrOrphanLedgerNotWired 表示板子没有装配决策账本：此时 `orphan.dispose` 一律
// 显式回错，**不得**只改内存状态——"处置没入账"等于没处置（重启即复活，
// 而人会以为自己处理过了）。
var ErrOrphanLedgerNotWired = errors.New("hub: orphan ledger port not wired")

// OrphanDisposeRequest 是一次"人对孤儿审批的处置"的入账事实。
//
// 它带的东西是账本必须回答的问题：谁拍的板（Actor/Surface）、拍的是哪张卡
// （Session/Decision）、当时看到的是什么（OpenedAt/OpenedSeq/HostUPID/
// Interaction —— 提案行的信息面从盘面事实重建，而不是从人的记忆里填）、
// 拍成了什么（Action）、为什么（Reason）。
type OrphanDisposeRequest struct {
	SessionID  string
	DecisionID string
	// Action 走 dto.DecisionDispositions() 的词表（void / reattach）。
	Action string
	Reason string
	// Actor / Surface 是处置人与处置面（审计要能区分 gui / tui / cli）。
	Actor   string
	Surface string
	// OpenedAt / OpenedSeq / HostUPID / Interaction 是盘上 approval.opened
	// 那一行的事实（提案行的来源）；老数据没有 Interaction 时为空。
	OpenedAt    time.Time
	OpenedSeq   uint64
	HostUPID    string
	Interaction *contracthub.InteractionView
	// At 是处置时刻（零值必须被拒：账本不许"现在"这种隐式时间）。
	At time.Time
}

// OrphanDisposition is one durable human disposition that must be replayed
// over legacy approval facts after the hub event journal becomes read-only.
type OrphanDisposition struct {
	DecisionID string
	Action     string
}

// OrphanLedger 是孤儿审批处置的入账口（append-only 决策账本）。
//
// 只给一个方法：本次处置要么整批进账（提案行 + orphan_dispose 行），要么一条
// 都不进。返回的 ID 是 orphan_dispose 那一行的 ID —— 盘面事实（approval.voided
// 载荷里的 ledger_id）与账本靠它对上号。
type OrphanLedger interface {
	RecordOrphanDispose(ctx context.Context, request OrphanDisposeRequest) (string, error)
	ListOrphanDispositions(ctx context.Context, sessionID string) ([]OrphanDisposition, error)
}
