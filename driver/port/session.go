package port

// session.go —— 会话的生命周期与驻留读面（owner：`application/session/*`；
// 板侧 unit：sessionunit）。
//
// 这里放的八个接口**各自属于一个 owner**：草稿入口、恢复、分叉、删除、归档、展示
// 元数据、目录读面、快照读数。它们**不能**被合成一个端口：没有哪个组件同时拥有
// 这八件事，合成后的接口只能由一个转发层满足，而转发层不拥有判据（plan §6 的反模式）。
//
// 命名纪律：**每一格都必须是今天真实存在的对应关系**（注释与事实同源，plan §5.2-3）。
// 左列是端口，右列是"它在线上叫什么 / 或者它根本不在线上"：
//
//	port.DraftStarter.Begin      → 板上 session.create（**不同形**：草稿入口无参数、
//	                               只回 error；线上命令面见 port.SessionLifecycle）
//	port.SessionResumer.Resume   → 板上 session.resume（同上，线上见 SessionLifecycle）
//	port.SessionCatalog          → 进程内宽读面：session.list 的**同一份**索引，
//	                               外加 SnapshotOf / GetSessionTranscript /
//	                               SessionInputIndex / WaitCatalogRefresh 这些
//	                               整份读数。线上只认 `port.Catalog`（列表）、
//	                               `port.Reads`（session.snapshot / session.history）
//	                               与窄口 `port.SessionInputIndexReader`
//	                               （session.input_index，v32）
//	port.SessionInputIndexReader → 板上 session.input_index（v32）：整会话全量用户
//	                               输入索引；split 下由 hubclient 同时满足 Catalog
//	                               与这个窄口，GUI 装配器按能力取用
//	port.ViewSnapshot.Snapshot   → **纯进程内**（mono）：渲染基线的整份快照。
//	                               线上那一屏是 `port.Reads.Snapshot`，两者同名不同物
//	port.SessionForker.ForkLatest→ **板上没有 session.fork**（C3/D25：不为端口造方法）。
//	                               只有 mono 形态成立；线上形态缺这一格时如实报"未装配"
//	port.SessionDeleter.Delete   → **板上没有 session.delete**；最近的线上方法是
//	                               session.evict，而 evict **不删记录**（只释放驻留，
//	                               列表里仍在）。两义不可互相顶替
//	port.SessionArchiver.Archive → **板上没有 session.archive**（同 Forker）
//	port.SessionMetaWriter       → **板上没有 session.meta**（契约里也没有方法常量）。
//	                               置顶在线上由 session.pin / session.unpin 承载；
//	                               别名/排序位今天只有 mono 落法
//
// 也就是说：这四个"板上没有"的格子（Forker / Deleter / Archiver / MetaWriter）
// 是 **mono 专有端口**，由 `boot/mono_session_adapter.go` 实现、`gui/dependencies.go`
// 消费。它们**不是**驱动面端口：`driver/hubclient` 一条都不实现，`boot.DriverPorts`
// 一格都不持有。要接驱动面必须先给板补方法（C3 记账 + 升 ProtoVersion），
// 不许在驱动侧"先声明着"。
//
// 形状来源：`gui/dependencies.go` 的同名接口（D2）；`application.*` 一律换回
// `contract/protocol` / `contract/dto` 的真身（别名关系见 `application/application.go`）。
//
// D23：`Snapshot` 与 `ListSessions` 也带 `ctx` 首参——它们今天读的是本进程内存
// （mono 形态下 `ctx` 被 `boot` 适配器丢弃），但形状不按"今天谁用得上"分叉。

import (
	"context"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// ViewSnapshot 是当前视图会话的快照读数（唯一 owner：`application/session/viewstate`
// 的 SnapshotApplication）。
//
// 快照是渲染层的唯一权威基线：状态、会话目录、运行期投影都在这一份里。owner 负责
// 深拷贝与"应用态补充"（状态行、草稿行、目录富化）的加锁顺序，端口只声明"读它"，
// 不拼第二份视图。
//
// 注意与 `port.Snapshot`（本包 `read.go` 的线上投影）的区别：那一个是**驱动渲染
// 需要的最小一屏**，来自板上帧；这一个是**进程内视图状态的整份快照**，只在
// 本地（mono）形态下由 owner 直接交出来。两者同名不同物，跨进程面只认前者。
type ViewSnapshot interface {
	// Snapshot 读当前视图会话的整份渲染基线。读不到（视图未装配）时必须让调用方
	// 看见，所以带 error（D21）——旧实现返回零值快照，前端会把"空会话"当真事实画。
	Snapshot(ctx context.Context) (protocol.Snapshot, error)
}

// SessionCatalog 是会话目录/记录读面与目录收敛等待（唯一 owner：
// `application/session/query` 的 Application）。
//
// 五条读法都只读持久化事实（不要求目标会话驻留）：目录、单会话快照、事件日志
// 区间、用户输入索引，以及"会改目录的命令返回前等一轮覆盖本次变更的刷新"。
//
// `WaitCatalogRefresh` 是**装配内部等待**（plan §1 第 9 行判定：不过界）：它等的是
// 本进程的目录收敛，跨进程之后没有对应语义，所以它只在本地面成立。
type SessionCatalog interface {
	// ListSessions 是会话目录的纯内存读（目录由 owner 持有、由事件推进），
	// 没有可失败的动作，因此不返回 error（D21）。
	ListSessions(ctx context.Context) []protocol.SessionInfo
	SnapshotOf(ctx context.Context, sessionID string) (protocol.SessionSnapshot, error)
	GetSessionTranscript(ctx context.Context, sessionID string, fromSeq, toSeq uint64) ([]protocol.TranscriptEvent, error)
	SessionInputIndex(ctx context.Context, sessionID string) (protocol.SessionInputIndex, error)
	WaitCatalogRefresh(ctx context.Context) error
}

// SessionInputIndexReader 是会话目录侧的可选读面：只有全量用户输入索引。
//
// split 形态的 catalog 实现（hubclient）同时满足 Catalog 与这个窄口；GUI 的
// driverSessionCatalog 用类型断言取用，旧/测试实现缺席时显式 UnwiredError，
// 不回空索引冒充"没有用户输入"。
type SessionInputIndexReader interface {
	SessionInputIndex(ctx context.Context, sessionID string) (protocol.SessionInputIndex, error)
}

// DraftStarter 进入新草稿会话（唯一 owner：`application/session` 的
// DraftEntryApplication）。草稿早分配 SID、旧会话收尾都在 owner 里。
type DraftStarter interface {
	Begin(ctx context.Context) error
}

// SessionResumer 把视图切到某个已存在会话（唯一 owner：`application/session`
// 的 ResumeApplication）：hot / restoring / cold 三条分支的选择在 owner 里。
//
// 跨进程时它不能从 frontend 直接调用 sessiond：线上形状
// `SessionLifecycle.ResumeSession` 先发 `session.resume` 给 hub，由 hub 找到或拉起
// 所属 sessiond；sessiond 再从 store 装载历史、上下文与 Runtime。hub 只路由并分配
// 写权 epoch，不持有恢复后的会话副本。
type SessionResumer interface {
	Resume(ctx context.Context, sessionID string) error
}

// SessionForker 从父会话最新完整轮次分叉（唯一 owner：`application/session`
// 的 ForkApplication）。
type SessionForker interface {
	ForkLatest(ctx context.Context, parentID string) (string, error)
}

// SessionDeleter 删除一条会话记录并释放驻留资源（唯一 owner：
// `application/session` 的 DeleteApplication）。
type SessionDeleter interface {
	Delete(ctx context.Context, sessionID string) error
}

// SessionArchiver 归档一条会话（唯一 owner：`application/session` 的
// ArchiveApplication）；运行中/待批的拒绝判据在 owner 里。
type SessionArchiver interface {
	Archive(ctx context.Context, sessionID string) error
}

// SessionMetaWriter 写会话展示元数据（唯一 owner：`application/session` 的
// MetaApplication）：置顶/别名/排序位，随会话目录下发。
type SessionMetaWriter interface {
	SetSessionMeta(ctx context.Context, sessionID string, meta protocol.SessionMeta) error
}

// SessionLifecycle 是会话生命周期的**跨进程命令面**（owner：板子的会话索引 + LRU）。
//
// 为什么它与上面那几个 owner 接口不同形：上面那些是**进程内**表述——`Begin` /
// `Resume` / `Delete` 只回 `error`，因为 owner 自己就是你问的那份状态的那一半；
// 跨进程之后驱动问不到"owner 内部改成什么样了"，把回执压成 error 等于让驱动
// 去猜（猜错的代价是 UI 上一条幽灵会话）。所以这一组每条都回一份**可判读的事实**：
// 索引里的那一行、分配到的 epoch、淘汰后的状态。
//
// 与板侧协议名对得上（读的人不必猜）：
//
//	port.SessionLifecycle.CreateSession   → session.create
//	port.SessionLifecycle.ResumeSession   → session.resume（frontend → hub → sessiond；
//	                                         内容恢复发生在 sessiond/Application + store）
//	port.SessionLifecycle.EvictSession    → session.evict
//	port.SessionLifecycle.SetSessionPinned→ session.pin / session.unpin
type SessionLifecycle interface {
	CreateSession(ctx context.Context, request CreateSessionRequest) (CreateSessionReceipt, error)
	ResumeSession(ctx context.Context, sessionID string) (ResumeSessionReceipt, error)
	EvictSession(ctx context.Context, sessionID string) (EvictSessionReceipt, error)
	SetSessionPinned(ctx context.Context, sessionID string, pinned bool) (PinReceipt, error)
}

// CreateSessionRequest 是新建会话的请求。State 空 = 板侧缺省（dormant）：
// 新建就占一份驻留是浪费，真要用它自然会 resume/turn.on。
type CreateSessionRequest struct {
	SessionID   string
	Title       string
	State       string
	WorkspaceID string
}

// CreateSessionReceipt 是新建回执：Session 是**索引里那一行**（驱动不必自己拼），
// Created=false 表示该 ID 已存在。
type CreateSessionReceipt struct {
	Session SessionSummary
	Created bool
}

// ResumeSessionReceipt 是唤醒回执：Epoch 是板子分配的写权代号。
type ResumeSessionReceipt struct {
	SessionID string
	State     string
	Epoch     uint64
}

// EvictSessionReceipt 是显式淘汰回执：State 是淘汰后板子看到的该会话状态。
type EvictSessionReceipt struct {
	Evicted bool
	Epoch   uint64
	State   string
}

// PinReceipt 是 pin / unpin 的回执：Session 是改完之后的那一行。
type PinReceipt struct {
	Session SessionSummary
	Pinned  bool
}
