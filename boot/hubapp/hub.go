package hubapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	settingsowner "github.com/RedHuang-0622/seelex/application/hub/settings"
	"github.com/RedHuang-0622/seelex/application/hub/units/boardunit"
	"github.com/RedHuang-0622/seelex/application/hub/units/sessionunit"
	"github.com/RedHuang-0622/seelex/application/hub/units/subagentunit"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/internal/hubwire"
	"github.com/RedHuang-0622/seelex/internal/startup"
	"github.com/RedHuang-0622/seelex/kernel/limit"
	"github.com/RedHuang-0622/seelex/store"
	storesession "github.com/RedHuang-0622/seelex/store/session"
	"github.com/RedHuang-0622/seelex/store/sessiontopology"
)

// HubOptions 是 seelex-hub 一次装配的全部输入。
//
// 入口只把「参数 + 构建期版本」装进来，其余判断都在这里——这样第二个入口（或
// 测试）不必各自复述一遍启动顺序（与 boot.Options 同一取向）。
type HubOptions struct {
	// Version 是构建期版本（internal/buildinfo.Version，可经 ldflags 注入）。
	Version string
	// Out 是装配回显与自检输出的去处；nil 表示 os.Stdout。
	Out io.Writer
	// StateDir 是 hub 的进程级状态目录（endpoint / 锁文件）；空表示
	// DefaultHubStateDir()。install_id 由它派生，所以同一个目录 = 同一个安装。
	StateDir string
	// PipePath 覆盖默认管道路径（`\\.\pipe\seelex-hub` / `<runtime>/seelex-hub.sock`）。
	// 生产留空；测试与多安装联调时用。
	PipePath string
	// DebugEndpoint 是内置 debug 驱动的**监听地址**（P6 的 wi-p6-headless）。
	// 空 = 不开 debug 面（endpoint 文件里不写 debug_endpoint）。
	// 非空必须是环回 host:port（`127.0.0.1:0` = 端口由系统分配）；**实际**地址
	// 回写 endpoint 文件，驱动据此发一帧（见 HubDebugRPC）。
	// 非环回地址是装配错误：debug 面没有鉴权，绑到 0.0.0.0 等于把板子交出去。
	DebugEndpoint string
	// Index 注入会话索引实现。空则用内存索引（P1 的派生数据实现）。
	// 给了 StorePath 时，冷启动会用 store 上扫到的会话往里填（wi-p3-reindex）：
	// 注入实现与盘上事实会被合并，索引行本身仍是派生数据。
	Index apphub.SessionIndex
	// StorePath 是数据根里的会话目录（与主程序 `-store` 同一口径：
	// `<dataRoot>/sessions`）。给定后 hub 用 **store 的持久 epoch 行** 仲裁写权
	// （`<dataRoot>/sessions-json/lease/…`，与 sessiond 同一个根）。
	// 留空 = 不装配租约仲裁：`host.register/heartbeat/append/deregister` 会显式回
	// METHOD_NOT_IMPLEMENTED。**不猜默认路径**是刻意的：猜错就是在错的根上发 epoch，
	// 两个宿主会拿到同一个期号（D9/D12）。
	StorePath string
	// Leases 直接注入仲裁实现（测试/装配方用）；非空时优先于 StorePath。
	Leases apphub.LeaseArbiter
	// EventHistory is the read-only legacy host-event source used for migration
	// and orphan compatibility. Explicit injection is for tests.
	EventHistory apphub.EventLogReader
	// Settings is the versioned settings owner. Explicit injection is for tests;
	// production leaves it nil and RunHub loads the state-file-backed owner.
	Settings apphub.SettingsOwner
	// Push 直接注入推送扇出器（测试/装配方用）；空则装配一个默认的
	// `application/hub.Fanout`（P1 的推送状态只在本进程内存里，重启即空）。
	Push *apphub.Fanout
	// Limits 是 LRU 淘汰参数（D13）。MaxLiveHosts 是唯一容量阈值；
	// MaxIdleMinutes 仅为旧配置兼容保留，不再触发 timeout 淘汰。
	// 零值 = 出厂值 4 / 15；由 kernel/limit 的配置值经入口传进来。
	Limits apphub.LRULimits
	// Launcher 是"把已淘汰会话拉起来"的端口（wi-p3-lru 的唤醒）。空 = 不能唤醒：
	// turn.on 指向没有宿主的会话时会显式回 HOST_UNREACHABLE，绝不假装受理。
	Launcher apphub.HostLauncher
	// Reads 是驱动读面的会话内容端口（wi-p4-driver-read）。**空 = 走宿主隧道**
	// （W4）：读的执行体在 sessiond（`boot/sessiond_reads.go` 的
	// SessionReadInvocations），板只做路由（`application/hub/server/host_reads.go`）。
	// 这一格只剩"显式注入"一个用途（测试夹具 / 装配方），板**不再自己开数据根查库**：
	// 那与 C6（hub 是网关不是引擎）相反，也是 W4 要拆掉的耦合。
	Reads apphub.SessionReads
	// HistoryWindow 是驱动读面的窗口口径（`limits.history_window`，出厂 200）。
	// 零值 = 由本函数从 kernel/limit 取（见下方装配），入口不必自己读。
	HistoryWindow int
	// ChildSpawnMaxPerParent 是每个上级会话允许派发的在册下级上限（`limits.child_spawn_max_per_parent`，
	// 出厂 0 = 不设上限，显式正整数才收紧）。零值 = 由本函数从 kernel/limit 取；显式非零值优先。
	ChildSpawnMaxPerParent int
	// OrphanLedger 是孤儿审批处置的入账口（wi-p5-orphan）。空 = 未装配：
	// orphan.dispose 显式回 METHOD_NOT_IMPLEMENTED（处置必须入账，不改半截状态）。
	// 给了 StorePath 而没注入时，本函数用 `boot/hub_decision.go` 的
	// store 适配器自动接线（落点 `<账本根>/.seelex/decisions/ledger.jsonl`）。
	OrphanLedger apphub.OrphanLedger
	// LedgerRoot 是决策账本的根（`<LedgerRoot>/.seelex/decisions/ledger.jsonl`）。
	// 空 = 取 StorePath 的父目录（数据根）。**不在别处再拼一个数据根**：
	// 账本落点猜错会出现"人处置过、账本里查不到"的账，而 append-only 补不回来。
	LedgerRoot string
	// SessiondBinary 是唤醒时要拉起的宿主可执行文件（P3）。空 = 探测
	// SEELEX_SESSIOND_BIN 或 hub 同目录下的 seelex-sessiond；见 HubHostLauncher。
	SessiondBinary string
	// DotSessiondBinary 是唤醒 Dot 纯聊天会话时要拉起的宿主可执行文件（v30 D8）。
	// 空 = 探测 SEELEX_DOT_SESSIOND_BIN 或同目录下的 seelex-dot-sessiond。
	DotSessiondBinary string
	// DispatchRecoveryGrace 是 T-RESUME 自愈宽限窗（<=0 取默认 30s；测试可注短窗口）。
	DispatchRecoveryGrace time.Duration
	// Dots 是 Dot 注册表端口（v26）。nil = 未注入；带 StorePath 时 RunHub 会用
	// <数据根>/dot 的 store/dot 实现自动接线（显式注入仅供测试）。
	Dots apphub.DotRegistry
	// DotPointers 是 Dot 指针与管辖权端口（v29）。nil = 未注入；带 StorePath 时自动接线。
	DotPointers apphub.DotSessionPointers
	// Now 可注入时钟；nil 用 time.Now。
	Now func() time.Time
	// BootID 可注入启动标识；空则探测（Windows 用开机时长，Linux 用 boot_id）。
	BootID string
	// ExitWhenDrained 让板在**一次 `board.shutdown` 收尾完成**之后自己退出（P2）。
	//
	// 为什么必须有这个开关：托盘"退出"要的是"整台机器收干净"，而收尾顺序是
	// 宿主先退、板后退。没有它，板会在宿主全没了之后继续常驻，级联就永远差最后一步
	// （supervisor 只能强杀板子——那正是"退了一半"）。关掉它就回到 P1 的形状
	// （收宿主、板继续常驻），这是本阶段的回滚口径。
	ExitWhenDrained bool
	// Tray makes the hub own the long-lived system tray. The GUI becomes a
	// closable frontend window and is launched/reopened by this process.
	Tray bool
	// GUIBinary and PluginsDir are used only by the hub-owned tray.
	GUIBinary  string
	PluginsDir string
	// MemoryBackend 注入记忆系统 v2 后端（测试或自定义装配方）；nil 时按需惰性拉起 seelex-memoryd。
	MemoryBackend MemoryBackend
	// MemorydBinary / MemorydAddr 是独立记忆进程 seelex-memoryd 的二进制路径与监听地址（留空自动探测/分配）。
	MemorydBinary string
	MemorydAddr   string
}

// HubApp 是一次 hub 装配的产物。
//
// P1 的能力边界写在 Health().Notes 与 hello 回执里：索引 + 握手 + 路由 + 观察者推送
// （wi-p1-push-rpc）+ 写权租约已接线，会话宿主（P2）还没有。
type HubApp struct {
	opts         HubOptions
	stateDir     string
	installID    string
	hub          contracthub.HubUPID
	lock         *instanceLock
	endpoint     HubEndpoint
	index        apphub.SessionIndex
	leases       apphub.LeaseArbiter
	push         *apphub.Fanout
	eventHistory apphub.EventLogReader
	// eventHistoryStores is the shared store handle opened for legacy reads.
	eventHistoryStores *store.Stores
	// sessionTopology / sessionGraph 是会话指针图的持久化面与派生索引（docs/arch/session-lineage.md）。
	// 没有数据根时为 nil；后续里程碑把 Wake 与删除级联接到图上。
	sessionTopology *sessiontopology.Store
	sessionGraph    *apphub.SessionGraph
	memory          *HubMemoryRouter
	server          *hubsrv.Server

	shutdownOnce sync.Once
	shutdownErr  error
	stopCh       chan struct{}
}

// newHubSessionTopology 装配拓扑表端口与图索引。stores 为 nil（显式注入 EventHistory 的
// 测试装配，没有数据根）时两者都为 nil：那块板没有盘可读，图索引无从建起。
func newHubSessionTopology(
	stores *store.Stores,
	rebuilder *transcriptTitleRebuilder,
	logf func(format string, args ...any),
) (*sessiontopology.Store, *apphub.SessionGraph) {
	if stores == nil || stores.Layout == nil || rebuilder == nil {
		var noTopology *sessiontopology.Store
		var noGraph *apphub.SessionGraph
		return noTopology, noGraph
	}
	// 定位规则不在这里手写：「会话属于哪个项目作用域」由 store 的权威定序回答
	// （绑定 → 记录自带绑定 → 已知项目里数据实际所在 → 未关联）；目录是否真的
	// 存在由 sessiontopology 自己核（不存在报 dto.ErrSessionDirectoryNotFound）。
	locate := func(sessionID string) (string, bool) {
		projectID := rebuilder.sessions.ResolveProjectForSession(sessionID)
		return projectID, projectID != ""
	}
	topology := sessiontopology.New(stores.Layout, locate)
	graph := apphub.NewSessionGraph(topology, logf)
	return topology, graph
}

// RunHub 装配控制板：抢单实例锁 → 起监听端 → 原子发布 endpoint → 交回可 Serve 的 App。
//
// 顺序不能换：**先锁再碰 endpoint**。反过来的话，第二个 hub 会在发现已被占用的
// 同一刻覆盖掉第一个 hub 的 endpoint，第一个 hub 从此在文件上"不存在"。
func RunHub(opts HubOptions) (*HubApp, error) {
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.Version == "" {
		return nil, errors.New("boot: hub 缺少 Version（应由入口传 internal/buildinfo.Version）")
	}
	if contracthub.ProtoVersion <= 0 {
		return nil, errors.New("boot: protoVersion 未声明（D25 要求唯一协议版本常量）")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	stateDir := opts.StateDir
	if stateDir == "" {
		stateDir = DefaultHubStateDir()
	}
	// 数据根（-store）在这里绝对化一次：hub 是数据根 owner，随后把绝对值交给
	// sessiond（launcher），下游不再按各自 CWD 二次解析。
	var storeRoot startup.SessionStorageRoot
	hasStoreRoot := strings.TrimSpace(opts.StorePath) != ""
	if hasStoreRoot {
		resolved, err := startup.ResolveSessionStorageRoot(opts.StorePath)
		if err != nil {
			return nil, fmt.Errorf("boot: hub 的 -store 解析失败：%w", err)
		}
		storeRoot = resolved
		opts.StorePath = resolved.StorePath
		// 入口先构造了宿主启动器（HubHostLauncher 会先打一行），那条路径已在
		// 那里回显；这里只在没有 launcher 的装配（测试/诊断）补首行。
		if opts.Launcher == nil {
			fmt.Fprintf(opts.Out, "session storage root=%s\n", storeRoot.StorePath)
			for _, line := range storeRoot.Warnings() {
				fmt.Fprintln(opts.Out, line)
			}
		}
	}
	installID := DeriveInstallID(stateDir)

	lock, err := acquireInstanceLock(stateDir, installID)
	if err != nil {
		return nil, err
	}
	// 从这里往下任何一步失败都必须放锁：否则"启动失败"会变成"永远起不来"。
	release := func() { _ = lock.Release() }
	// 数据根标记必须在**抢到单实例锁之后**才写/比：否则并发启动的第二个 hub
	// 可能在失败前覆盖掉第一个 hub 的权威根，后续 sessiond 全部被判不一致。
	if hasStoreRoot {
		if err := startup.CheckSessionRootMarker(stateDir, storeRoot, "hub"); err != nil {
			release()
			return nil, err
		}
	}

	bootID := opts.BootID
	if bootID == "" {
		bootID = CurrentBootID()
	}
	if bootID == "" {
		release()
		return nil, errors.New("boot: 无法确定本机 boot_id：拒绝启动（否则陈旧 endpoint 判定会退化成只看 pid）")
	}
	pipePath := opts.PipePath
	if pipePath == "" {
		pipePath = hubwire.DefaultPipePath()
	}
	startedAt := opts.Now().UTC()
	endpoint := HubEndpoint{
		Pipe:         pipePath,
		PID:          os.Getpid(),
		StartedAt:    startedAt,
		BootID:       bootID,
		ProtoVersion: contracthub.ProtoVersion,
		// DebugEndpoint 在 debug 监听端**真起来之后**才填（见下）：先写地址再监听，
		// 就是对外公布一个没人接的地址——P6 wi-p6-headless 补的正是这个缺口。
	}
	hubUPID := endpoint.HubUPID(installID)
	if err := hubUPID.Validate(); err != nil {
		release()
		return nil, fmt.Errorf("boot: hub 身份非法: %w", err)
	}

	// 上一份 endpoint 是陈旧的就报一行原因：这是"接管被强杀的上一个 hub"的唯一证据。
	previousNote := ""
	if previous, readErr := ReadHubEndpoint(stateDir); readErr == nil {
		status := previous.Status(opts.Now())
		if status.Alive {
			// 锁在自己手里却说它还活着：要么判活口径漏了，要么上一实例刚死在这一瞬。
			previousNote = fmt.Sprintf("覆盖了一份自称存活的 endpoint（pid=%d）：%s", previous.PID, status.Reason)
		} else {
			previousNote = fmt.Sprintf("接管陈旧 endpoint（pid=%d）：%s", previous.PID, status.Reason)
		}
	}

	listener, err := hubsrv.Listen(pipePath)
	if err != nil {
		release()
		return nil, fmt.Errorf("boot: hub 监听端: %w", err)
	}
	// debug 监听面（wi-p6-headless）：只有给了 --debug-endpoint 才起，且只绑环回。
	// 实际地址（端口由系统分配）回写 endpoint 文件；没起成功就**不写**地址。
	debug, err := listenDebugFace(opts.DebugEndpoint)
	if err != nil {
		_ = listener.Close()
		release()
		return nil, err
	}
	endpoint.DebugEndpoint = debug.Address
	// 两个监听端合成一个：同一个 Server、同一套帧协议与方法表（见 hubsrv.MultiListener）。
	// 只有主面时 MultiListener 原样返回，不多起协程；Close 会同时关掉两个。
	listener = hubsrv.MultiListener(listener, debug.Listener)
	index := opts.Index
	if index == nil {
		index = apphub.NewMemoryIndex()
	}
	leases, err := resolveLeases(opts)
	if err != nil {
		_ = listener.Close()
		release()
		return nil, err
	}
	// 推送扇出器：P1 的推送状态（seq / 重播环 / 观察者队列）只在本进程内存里。
	// 这里默认装配而不是留给调用方：一块"会握手、会回索引、却不会推"的板子
	// 对驱动来说只是半块板，装配缺失不该靠运行期才发现。
	push := opts.Push
	if push == nil {
		push = apphub.NewFanout(apphub.FanoutOptions{Now: opts.Now})
	}
	eventHistory, eventHistoryStores, err := resolveLegacyEvents(opts)
	if err != nil {
		_ = listener.Close()
		release()
		return nil, err
	}
	editFork, err := newHubEditForkFromStores(eventHistoryStores, opts.StorePath)
	if err != nil {
		if eventHistoryStores != nil {
			_ = eventHistoryStores.Close()
		}
		_ = listener.Close()
		release()
		return nil, err
	}
	var sessionRouter *store.Router
	if eventHistoryStores != nil {
		sessionRouter = eventHistoryStores.Router
	}
	sessionDataDeleter, err := newHubSessionDataDeleter(sessionRouter, opts.StorePath)
	if err != nil {
		if eventHistoryStores != nil {
			_ = eventHistoryStores.Close()
		}
		_ = listener.Close()
		release()
		return nil, err
	}
	workspaceBinder, err := newHubWorkspaceBinder(opts.StorePath)
	if err != nil {
		if eventHistoryStores != nil {
			_ = eventHistoryStores.Close()
		}
		_ = listener.Close()
		release()
		return nil, err
	}
	// 会话只读面（W4）：板这一侧**不再开数据根查库**——`opts.Reads` 只在显式注入
	// 时非 nil（测试夹具/装配方），其余一律由服务端走宿主隧道（host.invoke）。
	// 于是这里没有"读面句柄"要开、要关、要在失败路径上回滚。
	reads := opts.Reads
	// 索引重建（wi-p3-reindex）：必须在服务端装配**之前**，否则第一条 session.list
	// 会看到空索引、第一条推送会从 seq=1 重来。顺带把扇出器的 seq 起点抬到盘上事实。
	// 无标题会话的转录标题重建（QA 2026-11-13 发现 3）复用已打开的 store 读面；
	// 没开 store（显式注入 EventHistory 的测试装配）时跳过，标题行为与修复前一致。
	var titleRebuilder *transcriptTitleRebuilder
	if eventHistoryStores != nil {
		titleRebuilder, err = newTranscriptTitleRebuilder(eventHistoryStores.Router, opts.StorePath)
		if err != nil {
			_ = eventHistoryStores.Close()
			_ = listener.Close()
			release()
			return nil, err
		}
	}
	// 会话指针图的两侧落盘读面与内存派生索引（docs/arch/session-lineage.md）：
	// 与标题重建共用已打开的 store（Layout 与项目作用域解析）；没开 store 时两者为 nil，
	// 冷启动重建退回「只建索引树、不建图」。
	logf := func(format string, args ...any) {
		if opts.Out != nil {
			fmt.Fprintf(opts.Out, format+"\n", args...)
		}
	}
	sessionTopology, sessionGraph := newHubSessionTopology(eventHistoryStores, titleRebuilder, logf)
	index, err = prepareIndex(opts, index, push, titleRebuilder, sessionGraph)
	if err != nil {
		_ = listener.Close()
		release()
		return nil, err
	}
	// 读面窗口口径的默认值在这里兜底：入口（infra/hub）只做解析/装配/Run，
	// 不该为了一个配置项去 import kernel/limit（边界见
	// docs/arch/infra-binaries-and-entries.md §2）。零值 = 取 limits.history_window。
	if opts.HistoryWindow == 0 {
		opts.HistoryWindow = limit.Get().HistoryWindow
	}
	childSpawnMaxPerParent := opts.ChildSpawnMaxPerParent
	if childSpawnMaxPerParent == 0 {
		childSpawnMaxPerParent = limit.Get().ChildSpawnMaxPerParentOrDefault()
	}
	settingsOwner := opts.Settings
	if settingsOwner == nil {
		settingsOwner, err = settingsowner.NewPersistent(filepath.Join(stateDir, "hub-settings.json"))
		if err != nil {
			_ = listener.Close()
			if eventHistoryStores != nil {
				_ = eventHistoryStores.Close()
			}
			release()
			return nil, err
		}
	}
	// Dot 注册表（v26）：显式注入优先；带 StorePath 时自动接线到 <数据根>/dot。
	// 未装配（无 StorePath 也没注入）时服务端对 dot.list/dot.edit 显式回
	// CAPABILITY_MISSING，不退化成空实现。
	dots := opts.Dots
	if dots == nil && strings.TrimSpace(opts.StorePath) != "" {
		dots = newHubDotRegistryWithPluginsAndIndex(filepath.Dir(opts.StorePath), 0, opts.PluginsDir, index)
	}
	// v30 D4：聊天面与 Dot 指针共用数据根（各自独立装配，互不依赖）。
	var chatPort *hubChatPort
	dotPointers := opts.DotPointers
	if strings.TrimSpace(opts.StorePath) != "" {
		dataRoot := filepath.Dir(opts.StorePath)
		chatPort = newHubChatPortWithIndex(dataRoot, index)
	}
	if dotPointers == nil && strings.TrimSpace(opts.StorePath) != "" {
		dataRoot := filepath.Dir(opts.StorePath)
		dotPointers = newHubDotSessionPointers(dataRoot)
		// T5：旧 dot/dots.json 与旧 master 会话一次性幂等导入（不删旧数据）。
		if _, migrateErr := MigrateLegacyDots(context.Background(), dataRoot); migrateErr != nil && opts.Out != nil {
			fmt.Fprintf(opts.Out, "hub: legacy dot migration warning: %v\n", migrateErr)
		}
		// v30 M1：旧 dots_message 对话幂等迁入 chat_sessions/（原文件只读冻结；
		// 绑定改写 dot:<id> → chat:s-<id>，新写入走 chat: seam）。
		if chatReport, chatErr := MigrateDotConversationsToChatSessions(context.Background(), dataRoot); chatErr != nil && opts.Out != nil {
			fmt.Fprintf(opts.Out, "hub: chat migration warning: %v\n", chatErr)
		} else if chatReport.MigratedShards > 0 && opts.Out != nil {
			fmt.Fprintf(opts.Out, "hub: chat migration: shards=%d sessions=%d rebindings=%d\n",
				chatReport.MigratedShards, chatReport.CreatedSessions, chatReport.ReboundSessions)
		}
		// M1：空项目（project-e3b0c44298fc1c14）存量 framework-events.json 与 session-meta.json 幂等归并。
		if _, migrateErr := MigrateLegacyEmptyProjectData(context.Background(), dataRoot); migrateErr != nil && opts.Out != nil {
			fmt.Fprintf(opts.Out, "hub: legacy empty-project migration warning: %v\n", migrateErr)
		}
		// M3：旧 logs/ 与 sessiond/inflight/ 幂等复制到 runtime/{logs,inflight}/（保留旧文件）。
		if _, migrateErr := MigrateLegacyRuntimeDirs(dataRoot); migrateErr != nil && opts.Out != nil {
			fmt.Fprintf(opts.Out, "hub: legacy runtime migration warning: %v\n", migrateErr)
		}
	}
	// v30 M3：任务派发 KV 账本（派发即订阅 + 磁盘反向索引 + T-RESUME 自愈）。
	// 同一数据根装配；K 会话事件流读面复用 eventHistoryStores 的共享根 store
	// （只读）。数据根或根 store 缺席时不装配：dot.dispatch.* 显式回
	// CAPABILITY_MISSING，Worker 终态不回写看板。
	var dispatchPort *hubDispatchPort
	if strings.TrimSpace(opts.StorePath) != "" && eventHistoryStores != nil && eventHistoryStores.Router != nil {
		dispatchPort = newHubDispatchPort(filepath.Dir(opts.StorePath), eventHistoryStores.Router)
	}
	// ⚠ Go 的 typed nil：把 (*hubChatPort)(nil) / (*hubDispatchPort)(nil) 直接塞进
	// 接口字段，接口值就不等于 nil——服务端"未装配 → CAPABILITY_MISSING"的判据
	// 会失效，处理器拿着 nil 接收者继续调用，崩掉整条连接的 goroutine。
	// 2026-11-30 端口冒烟实测：注入 EventHistory（eventHistoryStores=nil）的板上
	// dot.dispatch.list 必崩。所以只在真装配出来时才赋给接口。
	var chatSessions apphub.ChatSessionLookup
	var chatContext apphub.ChatContextBuffer
	var chatManagers apphub.ChatSessionManager
	if chatPort != nil {
		chatSessions, chatContext, chatManagers = chatPort, chatPort, chatPort
	}
	var dispatchBoard apphub.DispatchBoardManager
	var dispatchSettlement apphub.DispatchSettlementSink
	if dispatchPort != nil {
		dispatchBoard, dispatchSettlement = dispatchPort, dispatchPort
	}
	// 展示状态事实账本（F4）：hub 是唯一 owner 与唯一写者。必须在服务端开始收帧
	// **之前**读回盘上事实，否则第一条 session.list 会把"跑完未读/模型失败"读成
	// 没有（重启后绿/红点消失）。
	statusLedger := newSessionStatusLedger(opts.StorePath, opts.Out)
	var browserBridge *hubBrowserBridge
	if opts.StorePath != "" {
		browserBridge = newHubBrowserBridge(filepath.Dir(opts.StorePath))
	} else {
		browserBridge = newHubBrowserBridge("")
	}
	roleResolver := newHubRoleResolver("")
	if opts.StorePath != "" {
		roleResolver = newHubRoleResolver(filepath.Dir(opts.StorePath))
	}
	topologyRouter, topologyLogs, viewLeases := assembleHubTopology(opts.StorePath, newHubEventRangeBackend(eventHistoryStores), opts.Now)
	memoryRouter := newHubMemoryRouterFromOptions(opts)
	serving, err := hubsrv.New(hubsrv.Options{
		Hub:                      hubUPID,
		Index:                    index,
		WorkspaceBinder:          workspaceBinder,
		Leases:                   leases,
		Push:                     push,
		Settings:                 settingsOwner,
		EventHistory:             eventHistory,
		Limits:                   opts.Limits,
		Launcher:                 opts.Launcher,
		Graph:                    sessionGraph,
		Reads:                    reads,
		EditFork:                 editFork,
		SessionDataDeleter:       sessionDataDeleter,
		SessionStatus:            statusLedger,
		Dots:                     dots,
		DotPointers:              dotPointers,
		TopologyRouter:           topologyRouter,
		TopologyLogs:             topologyLogs,
		ViewLeases:               viewLeases,
		DraftPluginCatalog:       func() []protocol.PluginInfo { return loadStaticPluginCatalog(opts.PluginsDir) },
		DraftAgentProfileCatalog: func() []dto.AgentProfile { return loadStaticAgentProfileCatalog(opts.StorePath) },
		// v30 D4：聊天会话面（仲裁只读索引 + 群聊静默记账缓冲）。同一份数据根
		// 装配；数据根拿不到时不装配（turn.on 退回 v29 普通投递语义）。
		ChatSessions:        chatSessions,
		ChatContextBuffer:   chatContext,
		ChatSessionsManager: chatManagers,
		// v30 M3：任务派发账本写读面 + Worker 终态回写面（同一实现双口）。
		DispatchBoard:           dispatchBoard,
		DispatchSettlement:      dispatchSettlement,
		ManageFrontendLifecycle: true,
		FrontendKiller:          killFrontendProcess,
		// 读面的窗口口径从这里进服务端：入口（infra/hub）把它从 kernel/limit 的
		// limits.history_window 读进来，服务端只认这一个数。
		HistoryWindow: opts.HistoryWindow,
		// 每父在册下级上限从这里进服务端：显式选项优先，零值从 kernel/limit 读取。
		ChildSpawnMaxPerParent: childSpawnMaxPerParent,
		// 孤儿审批处置的账本落点（wi-p5-orphan）：没装配时服务端显式拒绝处置，
		// 不会"只改内存状态"。
		OrphanLedger: resolveOrphanLedger(opts),
		// 板级收工的收尾口径（P2）：开关开 = 收完自己退；关 = 只收宿主、板常驻。
		ExitWhenDrained:        opts.ExitWhenDrained,
		TelemetryBuiltinScript: resolveTelemetryBuiltinScript(),
		TelemetryPipe:          pipePath,
		ToolCapabilities:       browserBridge,
		BrowserActions:         browserBridge,
		ResolveSubagentRole:    roleResolver.ResolveSubagentRole,
		WorkerPlugins:          newHubWorkerPluginCatalog(opts.PluginsDir),
		Memory:                 memoryRouter,
		BuildID:                "seelex-hub@" + opts.Version + "+proto" + strconv.Itoa(contracthub.ProtoVersion),
		Listener:               listener,
		Now:                    opts.Now,
		Out:                    opts.Out,
		SessionResidency: sessionunit.New(sessionunit.Options{
			Index: index, EventHistory: eventHistory, Push: push, Now: opts.Now,
			Logf: func(format string, args ...any) {
				if opts.Out != nil {
					fmt.Fprintf(opts.Out, format+"\n", args...)
				}
			},
		}),
		BoardPresence:      &boardunit.Presence{},
		SubagentProjection: subagentunit.Projection{},
	})
	if err != nil {
		_ = listener.Close()
		release()
		return nil, fmt.Errorf("boot: hub 服务端装配: %w", err)
	}
	// endpoint 在监听端就绪之后才发布：驱动只要看见它，就一定连得上。
	if err := WriteHubEndpoint(stateDir, endpoint); err != nil {
		_ = serving.Close()
		release()
		return nil, err
	}
	app := &HubApp{
		opts: opts, stateDir: stateDir, installID: installID, hub: hubUPID,
		lock: lock, endpoint: endpoint, index: index, leases: leases, push: push,
		eventHistory: eventHistory, eventHistoryStores: eventHistoryStores,
		sessionTopology: sessionTopology, sessionGraph: sessionGraph,
		memory: memoryRouter, server: serving,
		stopCh: make(chan struct{}),
	}
	// UI 视图租约低频到期清理（10s）：浏览器崩溃未发 view.detach 时自动摘除僵尸租约，
	// Shutdown 关闭 app.stopCh 即刻退出无泄漏。
	if viewLeases != nil {
		go func() {
			ticker := time.NewTicker(10 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-app.stopCh:
					return
				case now := <-ticker.C:
					viewLeases.SweepExpired(now.UTC())
				}
			}
		}()
	}
	// v30 M3（S21/裁决 12）：T-RESUME 自愈挂宽限窗——冷启动后给重连宿主一个
	// 再登记窗口（宽限内不判死），窗口过后仍标 running 且无活宿主的 Worker
	// 置 interrupted + unread（通知绝不丢）。Shutdown() 关闭 stopCh 立即终止等待。
	if dispatchPort != nil {
		grace := opts.DispatchRecoveryGrace
		if grace <= 0 {
			grace = dispatchRecoveryGrace
		}
		go func() {
			timer := time.NewTimer(grace)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-app.stopCh:
				return
			}
			marked, err := dispatchPort.RecoverInflightDispatches(func(workerSessionID string) bool {
				return serving.HasLiveHost(workerSessionID)
			})
			if err != nil {
				fmt.Fprintf(opts.Out, "hub: T-RESUME 自愈失败: %v\n", err)
				return
			}
			if len(marked) > 0 && opts.Out != nil {
				fmt.Fprintf(opts.Out, "hub: T-RESUME 自愈：%d 个在途 Worker 置 interrupted+unread（%v）\n", len(marked), marked)
			}
		}()
	}
	fmt.Fprintf(opts.Out, "seelex-hub 就绪：pipe=%s pid=%d proto=v%d install=%s\n",
		pipePath, endpoint.PID, endpoint.ProtoVersion, installID)
	fmt.Fprintf(opts.Out, "单实例锁：%s；发现文件：%s\n", lock.Describe(), HubEndpointPath(stateDir))
	if eventHistory != nil {
		fmt.Fprintf(opts.Out, "事件历史：store 只读兼容（迁移/孤儿审批；hub 不写会话事件）\n")
	} else {
		fmt.Fprintf(opts.Out, "事件历史：未装配（孤儿审批历史读面不可用；用 --store-path 装配）\n")
	}
	// 读面走哪条路由必须回显：这是"这块板的 session.snapshot 读的是谁"
	// 的现场判据，与 hello.features.read_api 同一个事实的两个读法（W4）。
	if reads != nil {
		fmt.Fprintf(opts.Out, "会话读面：注入的只读端口（测试/装配方；session.snapshot / session.history 走本进程，窗口口径=%d）\n",
			opts.HistoryWindow)
	} else {
		fmt.Fprintf(opts.Out, "会话读面：宿主隧道 host.invoke（session.snapshot / session.history 由该会话的 sessiond 读盘，窗口口径=%d）\n",
			opts.HistoryWindow)
	}
	// debug 面开没开必须回显：这是「seelex-hub debug rpc 能不能用」的现场判据，
	// 与 endpoint 文件里的 debug_endpoint 是同一个事实的两个读法。
	fmt.Fprintf(opts.Out, "debug 端点：%s\n", debug.Note)
	if previousNote != "" {
		fmt.Fprintf(opts.Out, "endpoint：%s\n", previousNote)
	}
	return app, nil
}

// resolveLeases 选租约仲裁实现：显式注入 > StorePath 指向的持久 epoch > 未装配。
//
// 第三种情况是**有意的拒绝**而不是降级：hub 内存里存一份 epoch 会让"重启丢了
// epoch 就双写"（D9 的原话），所以宁可不仲裁，也不假装仲裁。
func resolveLeases(opts HubOptions) (apphub.LeaseArbiter, error) {
	if opts.Leases != nil {
		return opts.Leases, nil
	}
	storePath := strings.TrimSpace(opts.StorePath)
	if storePath == "" {
		var unwired apphub.LeaseArbiter // 未指定 StorePath 时有意保持未装配
		return unwired, nil
	}
	// 与 boot.InitStore 同一口径：epoch 根 = `<filepath.Dir(StorePath)>/sessions-json`，
	// 即 jsonRepository.root。用 Config.Normalize 求它而不是自己拼字符串：
	// 拼错了就是一个"看起来对"的第二个数据根。
	config, err := storesession.Config{}.Normalize(filepath.Dir(storePath))
	if err != nil {
		return nil, fmt.Errorf("boot: hub 租约数据根: %w", err)
	}
	return store.NewLeaseArbiter(store.NewLeaseEpochStore(config.Path)), nil
}

// Leases 返回装配的租约仲裁端口（nil = 未装配；测试与诊断用）。
func (a *HubApp) Leases() apphub.LeaseArbiter { return a.leases }

// Push 返回装配的推送扇出器（观察者注册与时序判据用）。
//
// 它也是宿主侧唯一的"发布事件"入口：P1 还没有事件存储，宿主 append 的事件
// 由装配方经它扇出；P2 接线后仍走同一处（扇出不重造）。
func (a *HubApp) Push() *apphub.Fanout { return a.push }

// Serve 是 hub 的常驻循环（accept + 每连接一个 goroutine），阻塞到 Shutdown。
//
// `--exit-when-drained`（P2）：多一条退出路径——一次 `board.shutdown` 把在册宿主
// 收干净之后，板自己退。这不是"没有人连就退"（前端随时可以走，板必须常驻），
// 而是"整台机器收工"这唯一一件事的收尾。
func (a *HubApp) Serve() error {
	if a == nil || a.server == nil {
		return fmt.Errorf("%w（hub 未完成装配）", shared.ErrRuntimeNotWired)
	}
	if !a.opts.ExitWhenDrained {
		return a.server.Serve()
	}
	served := make(chan error, 1)
	go func() { served <- a.server.Serve() }()
	select {
	case err := <-served:
		return err
	case <-a.server.Drained():
		fmt.Fprintf(orStdout(a.opts.Out), "收尾完成：在册宿主清零，板退出（--exit-when-drained）\n")
		return a.server.Close()
	}
}

// Shutdown 按「先断流、再销名、最后放锁」的顺序释放资源，幂等。
//
// 顺序理由：endpoint 是给外人看的承诺，锁是给下一个自己看的门槛。
// 先删 endpoint 再停监听端，会有一小段「文件没了但管道还活着」的错位；
// 先停监听端再删文件，最坏只是有人连到一个正在关闭的管道并收到 EOF——可重试。
func (a *HubApp) Shutdown() error {
	if a == nil {
		return nil
	}
	a.shutdownOnce.Do(func() {
		if a.stopCh != nil {
			close(a.stopCh)
		}
		var failures []error
		if a.server != nil {
			failures = append(failures, a.server.Close())
		}
		if a.memory != nil {
			failures = append(failures, a.memory.Close())
		}
		if a.stateDir != "" {
			failures = append(failures, RemoveHubEndpoint(a.stateDir))
		}
		if a.eventHistoryStores != nil {
			failures = append(failures, a.eventHistoryStores.Close())
		}
		if a.lock != nil {
			failures = append(failures, a.lock.Release())
		}
		a.shutdownErr = errors.Join(failures...)
	})
	return a.shutdownErr
}

// Endpoint 返回本进程发布的发现文件内容（调试与测试用）。
func (a *HubApp) Endpoint() HubEndpoint { return a.endpoint }

// HubUPID 返回本进程的板身份。
func (a *HubApp) HubUPID() contracthub.HubUPID { return a.hub }

// Server 交出服务端句柄（运维与测试读面：宿主生命周期顺序、drained 记录）。
//
// 只用于读取派生观察面（Lifecycle / DrainedRecords），不用于驱动业务方法——
// 方法面一律走协议（否则会绕开 fencing 与协议语义）。
func (a *HubApp) Server() *hubsrv.Server { return a.server }

// Memory 返回 Hub 侧记忆系统 v2 路由器（负责 memory.* 路由、Dot 管辖权门禁与 memoryd 故障隔离）。
func (a *HubApp) Memory() *HubMemoryRouter {
	if a == nil {
		return nil
	}
	return a.memory
}

// DispatchMemoryMethod 分发 memory.* 与 session.composer_activity 控制面方法。
func (a *HubApp) DispatchMemoryMethod(ctx context.Context, method string, params json.RawMessage) (any, *contracthub.ProtocolError) {
	if a == nil || a.memory == nil {
		return nil, contracthub.NewProtocolError(contracthub.ErrCodeCapabilityMissing, "hub memory router is not wired")
	}
	switch method {
	case contracthub.MethodMemoryEnqueue,
		contracthub.MethodMemoryStatus,
		contracthub.MethodMemoryRollback,
		contracthub.MethodMemoryPause,
		contracthub.MethodMemoryResume,
		contracthub.MethodSessionComposerActivity:
		return a.memory.Dispatch(ctx, method, params)
	default:
		return nil, contracthub.NewUnknownMethodError(method)
	}
}

// LiveSessionIDs returns the sessiond hosts currently claimed by the board.
func (a *HubApp) LiveSessionIDs() []string {
	if a == nil || a.server == nil {
		return nil
	}
	return a.server.LiveSessionIDs()
}

// CloseFrontends closes connected frontends without stopping the board or its
// sessiond hosts.
func (a *HubApp) CloseFrontends(reason string) {
	if a != nil && a.server != nil {
		a.server.CloseManagedFrontends(reason)
	}
}

// StopSessiondHosts drains or kills all claimed sessiond hosts while keeping
// the board available for a later GUI launch.
func (a *HubApp) StopSessiondHosts(force bool, timeoutMS int) ([]string, error) {
	if a == nil || a.server == nil {
		return nil, errors.New("boot: hub is not assembled")
	}
	return a.server.StopManagedHosts(force, timeoutMS)
}

// RequestFullShutdown requests the same bounded lifecycle used by
// board.shutdown and waits for sessiond hosts to drain.
func (a *HubApp) RequestFullShutdown(mode string, timeoutMS int) error {
	if a == nil || a.server == nil {
		return errors.New("boot: hub is not assembled")
	}
	_, err := a.server.RequestDefaultShutdown(mode, timeoutMS)
	return err
}

// Index 返回装配进来的会话索引（P2 起宿主注册要往里写行）。
func (a *HubApp) Index() apphub.SessionIndex { return a.index }

// LegacyEvents returns the read-only legacy event source (nil = absent).
func (a *HubApp) LegacyEvents() apphub.EventLogReader { return a.eventHistory }

// HubSelfCheck 只做参数与身份校验：不抢单实例锁、不发布 endpoint、不起监听端。
//
// 存在的理由：`--version` / `--health` 必须能在「另一个 hub 正跑着」的时候照常返回。
// 让自检路径去抢锁，会得出「另一个实例有害」的假结论（自检把正常状态报成冲突）。
func HubSelfCheck(opts HubOptions) (Health, error) {
	if opts.Version == "" {
		return Health{}, errors.New("boot: hub 缺少 Version（应由入口传 internal/buildinfo.Version）")
	}
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	stateDir := opts.StateDir
	if stateDir == "" {
		stateDir = DefaultHubStateDir()
	}
	bootID := opts.BootID
	if bootID == "" {
		bootID = CurrentBootID()
	}
	if bootID == "" {
		return Health{}, errors.New("boot: 无法确定本机 boot_id")
	}
	pipePath := opts.PipePath
	if pipePath == "" {
		pipePath = hubwire.DefaultPipePath()
	}
	endpoint := HubEndpoint{
		Pipe:          pipePath,
		PID:           os.Getpid(),
		StartedAt:     opts.Now().UTC(),
		BootID:        bootID,
		ProtoVersion:  contracthub.ProtoVersion,
		DebugEndpoint: opts.DebugEndpoint,
	}
	app := &HubApp{
		opts: opts, stateDir: stateDir, installID: DeriveInstallID(stateDir),
		hub: endpoint.HubUPID(DeriveInstallID(stateDir)), endpoint: endpoint,
	}
	return app.Health(), nil
}

// Health 返回本进程自检读数：不依赖外部服务，只描述自己。
func (a *HubApp) Health() Health {
	return shared.NewHealth("seelex-hub", a.opts.Version, true,
		"已接线：单实例锁 / endpoint 发现 / hello 握手 / session.* / board.* / host.* / observer.* / dot.* / memory.*（惰性拉起 seelex-memoryd）",
		"未传 --store-path 时写权租约与磁盘会话历史不启用（仅控制面与内存索引）",
		"--health 只做自检，不抢单实例锁、不发布 endpoint",
		"pipe="+a.endpoint.Pipe+" pid="+fmt.Sprint(a.endpoint.PID)+" boot_id="+a.endpoint.BootID)
}
