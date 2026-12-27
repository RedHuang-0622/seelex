package gui

// driver_deps.go —— **split 形态下 GUI 的驱动侧装配器**（W8/GUI 步）。
//
// 这份文件回答一个问题：**把一条已握手的板连接折成 `gui.Dependencies` 之后，哪几格
// 真的通了、哪几格明说不通、为什么**。映射表就在下面（第一张表），它是与用户对账的
// 唯一依据：代码里每接一格都必须在这里有一行，每不接一格都必须写清缺哪条 RPC。
//
// ── 为什么参数不是 `boot.DriverPorts` ─────────────────────────────────────────
//
// `boot` 已经 import `gui`（`boot/frontend_gui.go`），所以 `gui` **不能**反过来 import
// `boot`——那是编译期的环。因此这里收的是 `DriverPortSet`：`boot.DriverPorts` 里
// GUI 用得上的端口最小镜像（字段名与那边逐字一致，装配处就是字段搬运：
// `gui.DriverDependencies(gui.DriverPortSet{Catalog: p.Catalog, …}, opts)`）。
//
// 为什么不收 `*hubclient.Client`（那样更省事）：装配器的输入该是**端口**而不是某个
// 客户端实现——判据用例要用假端口喂它，客户端可以有第二份（`test/` 里已有两种连线）。
// 也不收七个位置参数：同型参数（三个 ctx+string）一旦顺序写错，编译期一句话都不会说。
//
// ── 映射表（格 → 端口 → 板上 RPC → 状态）────────────────────────────────────
//
//	ViewSnapshot    ← Reads.Snapshot            session.snapshot                已接（投影见下）
//	History         ← Reads.History             session.history                 已接（驱动侧窗口）
//	SessionCatalog  ← Catalog + Reads           session.list / session.snapshot / session.input_index 部分接（2 格明说没有）
//	  · ListSessions        ← Catalog.ListSessions        session.list          已接
//	  · SnapshotOf          ← Reads.Snapshot              session.snapshot      已接（会话粒度投影）
//	  · GetSessionTranscript ← —               板上没有按 (from,to) 区间读的办法   未接
//	  · SessionInputIndex   ← Catalog.(SessionInputIndexReader) session.input_index 已接（v32）
//	  · WaitCatalogRefresh  ← —                          目录收敛是本进程语义     未接
//	SessionSubmit   ← Conversation.Chat        conversation.chat              已接（纯文本 Application 路由）
//	                ← Conversation.Chat        conversation.chat(+document_refs) 已接（带文档 refs；宿主解析成随行文档）
//	                ← SessionSubmitter         turn.on.attachments            已接（带图 refs；宿主解析并恢复随图）
//	Submission      ← Conversation.Chat        conversation.chat（视图会话）   已接（Application 路由）
//	Turn            ← Turns.StopTurn           turn.off                       部分接（见下）
//	Interaction     ← Answers.AnswerInteraction interaction.answer             已接
//	Resume          ← Lifecycle.ResumeSession  session.resume                 已接
//	Meta            ← Lifecycle.SetSessionPinned session.pin/unpin            部分接（只置顶位）
//	Observations    ← Observations             observer.register/ack          已接（补驱动身份，换代先注销）
//	Residency       ← Residency                board.shutdown                 已接（原样交端口）
//	SubagentDetail  ← SubagentDetail           execution.subagent_detail      已接（v25 详情读，隧道到归属宿主）
//	Subagents       ← Subagents.SubagentList   execution.subagent_list        已接（快照 runtime.subagent_lists，代理树读面）
//	Composer        ← MediaActions             media.attach/resolve/read      已接（输入框图片）
//	Accounts/Switches/Goals/RoleSettings/Completion/Prompts/Perf/MessageEdit/
//	Queue/Conversation/HistorySearch/References/WorkspaceCatalog/WorkspaceActions/
//	Schedules/WorkItems/RoleSessions/ToolRecords/
//	Draft/Fork/Delete/Archive 的其余格、Meta 的别名与排序位
//	                ← —                        板上没有对应 RPC                未接（桩见 driver_stubs.go）
//
// 三条必须说清的判断（不是"暂时没空"，是判据）：
//
//  1. **`Subagents` 的 `Detail` 已过界、`ClearTree` 不过界**：GUI 的 `Subagents` 是
//     `port.SubagentInspector`（`Detail`/`ClearTree`）。v25 起详情的线上通道是
//     `execution.subagent_detail`（本表 `SubagentDetail` 一格，sessionID 是隧道路由键）；
//     `ClearTree` 是写面、有副作用且无回执，板上没有 `execution.subagent_clear`，
//     split 形态下保持显式未接线。所以 `DriverPortSet` 收的是窄面 `SubagentDetailReader`
//     而不是 `port.SubagentInspector`：收下一个半数方法没有落点的宽接口就是装饰字段（D17）。
//     弹窗回退链：`SubagentDetail`（线上）→ `Subagents.Detail`（mono 测试回退）→
//     unwired 显式报错。**列表读面走另一格**：`DriverPortSet.Subagents`（
//     `port.Subagents`，只有 `SubagentList`）由 `ViewSnapshot` 消费，填快照的
//     `runtime.subagent_lists`；它与 `gui.Dependencies.Subagents`（Inspector）是
//     两个概念，后者保持 unwired 不假装有列表。
//  2. **`Orphans` 同理**：板上确实有 `orphan.list/dispose`，但 `gui.Dependencies` **没有**
//     这一格（GUI 的孤儿卡走视图事件通道），所以装配器也不收它。
//  3. **没有 error 通道的格**（`Switches.SessionReleaseWindow` / `ToolRecords.Board|Enabled`
//     / `WorkItems.SessionLive|SessionPage` / `Prompts.Layers`）只能返回零值；它们由
//     `driver_stubs.go` 的 `noteUnwiredOnce` 各打一行原因，**不静默**。
//
// ── 投影（projection）不是"假装"──────────────────────────────────────────────
//
// `protocol.Snapshot` 是**引擎的整份视图状态**（运行原件、todo/plan/teammate 看板、
// 上下文压缩记录…），板上 `session.snapshot` 给的是**一屏会话内容 + 元信息**。所以
// split 形态下的快照是**有损投影**，只填板上真有的四类事实：会话身份、可见行、
// 待批项、窗口位置。其余字段留零值，**不编造**（前端据此显示偏空是真的偏空）。
// 这条边界写进 `projectDriverSnapshot` 的注释，并随映射表一起对账。

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/boardview"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// DriverPortSet 是 GUI 装配器要的七格端口（`boot.DriverPorts` 的最小镜像）。
//
// 只声明用得上的格：多一格就多一处"这格谁交"的第二份说法（D17）。装配处（boot 的
// split GUI 入口）做七行字段搬运即可——gui 不能 import boot，反过来可以。
type DriverPortSet struct {
	// Catalog 是 `session.list`：列会话。
	Catalog port.Catalog
	// Reads 是 `session.snapshot` / `session.history`：把对话画出来的两格。
	Reads      port.Reads
	EventReads port.EventReads
	// Lifecycle 是 `session.create|resume|evict|pin|unpin` 的命令面。
	Lifecycle port.SessionLifecycle
	// Turns 是 `turn.on` / `turn.off`：提交与中止。
	Turns port.Turns
	// Answers 是 `interaction.answer`：裁决待批项。
	Answers port.Answers
	// Observations 是 `observer.register/ack`：事件管道。
	Observations port.Observations
	// Residency 是 `board.shutdown`：托盘退出的唯一真退出。
	Residency port.Residency
	// Subagents 是 `execution.subagent_list`：每会话的子代理摘要集合，只有读面
	// （快照据此填 `runtime.subagent_lists`，前端代理树唯一数据源）。它与
	// `gui.Dependencies.Subagents`（`port.SubagentInspector` 的 Detail/ClearTree）
	// 不是同一件事：那个是详情/清理，这里是线上列表读。
	Subagents port.Subagents
	// GoalActions is the explicit-session goal write shape.
	GoalActions           port.GoalActions
	ToolRecordActions     port.ToolRecordActions
	ReferenceActions      port.ReferenceActions
	RoleSessionActions    port.RoleSessionActions
	AccountViewActions    port.AccountViewActions
	WorkspaceReadActions  port.WorkspaceReadActions
	Queue                 port.Queue
	MessageEdit           port.MessageEdit
	Conversation          port.ConversationSessions
	HistorySearchActions  port.HistorySearchActions
	SwitchActions         port.SwitchActions
	RoleSettings          port.RoleSettings
	WorkspaceWriteActions port.WorkspaceWriteActions
	MediaActions          port.MediaActions
	WorkItemActions       port.WorkItemActions
	ScheduledTaskActions  port.ScheduledTaskActions
	Dots                  port.Dots
	// DotTaskBoard 是 `dot.dispatch.list`（v30 M4/S19）：Dot 任务 KV 看板读面。
	DotTaskBoard port.DotTaskBoard
	// DotChatSessions 是 `dot.chat.list`（v30 M4/S19）：Dot 聊天窗口读面。
	DotChatSessions port.DotChatSessions
	// PromptOptimizer 是 `prompt.optimize`（v30 M4/D11）：提示词优化隧道面。
	PromptOptimizer   port.PromptOptimizer
	DotActions        port.DotActions
	DotPointers       port.DotPointers
	SessionSubmitter  port.SessionSubmitter
	AccountActions    port.AccountActions
	SessionForker     port.SessionForker
	SessionDeleter    port.SessionDeleter
	SessionArchiver   port.SessionArchiver
	SessionMetaWriter port.SessionMetaWriter
	// Telemetry 是 `telemetry.configure` / `telemetry.status`：外挂监控控制与状态面。
	Telemetry port.Telemetry
	// ToolCapabilities 是 `runtime.tool_capabilities` / `.set`：工具族开关面。
	ToolCapabilities port.ToolCapabilityActions
	// BrowserProjection 是 `browser.action`：受控浏览器投影、直接键鼠输入与人工接管面。
	BrowserProjection port.BrowserProjectionActions
}

// DriverOptions 是装配器的三个可选项（都有合理缺省）。
type DriverOptions struct {
	// DriverID 只用于错误文本与诊断（板侧身份由 hello 决定，不在这里）。
	DriverID string
	// InitialSessionID 是**驱动侧视图会话**的初值：视图会话是前端本地状态
	// （`port.local.go` 的判定），板上不问它从哪来。空 = 还没选会话（第一次读
	// 快照会明说"没有视图会话"，不返回空快照骗人）。
	InitialSessionID string
	// Report 是"被签名吞掉的失败"的上报口（`ListSessions` 没有 error 通道之类）。
	// 缺省丢弃；生产装配处应挂一行 stderr。
	Report func(string)
}

// DriverView 是**驱动侧的视图状态**：当前视图会话 + 已经加载的历史窗口。
//
// 为什么它必须存在：mono 形态下"当前视图会话"和"已翻到第几页"都活在引擎的视图
// 状态里；split 形态下引擎在别的进程，这两件事**只能由驱动自己记**（plan §1 第 17/18
// 行：视图会话、翻页窗口都不过界）。所以它不是缓存、不是第二份真相：板上没有这份
// 事实，它就是这个前端的本地状态。
type DriverView struct {
	driverID string
	reads    port.Reads
	report   func(string)

	mu sync.Mutex
	// view 是**视图缓存**：视图会话 + 翻页窗口（tail/older/more/窗口口径）。
	// 规则在 `driver/boardview` 一份——TUI 的 `tui.DriverClient` 用的是同一份（那个包的
	// 注释里是逐条抽出来的行为清单 B1..B12 与两边明确保留的差异 D1..D9）。
	// 本类型只剩"视图会话的入口（Select）/ 幂等键序号"这两件 GUI 自己的事。
	view boardview.Cache
	// seq 是驱动本地幂等键的序号（turn.on / interaction.answer 的 client_msg_id）。
	seq uint64
	// bookmarks 是**每会话挂接书签**（B3/B4，mu 保护）：键是会话，值是该会话
	// 最近一次 attach 回执的 (host_epoch, watermark)。watermark 是 source_seq
	// 坐标（持久 transcript 行号）——与 Bridge.sessionCursors 的推送 seq 是两条
	// 坐标轴，永不互相比较。后台同步（B4）按它做增量补读；内存上界由
	// syncBackgroundOnce 的目标数上界与 prune 维持。
	bookmarks        map[string]*sessionBookmark
	inputSuggestions []dto.Suggestion
	// interactionOwners 是**待批卡片的归属会话表**（mu 保护）：键是待批 ID，
	// 值是开这张卡的会话（`session.snapshot` 回执的 session_id）。
	//
	// 为什么必须记：split 形态下 `interaction.answer` 的 `session_id` 是板上定位
	// 待决项的唯一键（`residency.Prompt(sessionID, decisionID)`）。此前这里一律拿
	// "当前视图会话"去填——人一旦在看别的会话（例如刚 spawn 出来的子会话）去点那张
	// 卡，板子答 SESSION_NOT_FOUND，裁决永远到不了宿主，卡与那一轮就一起卡住。
	// 卡片自己写着它属于哪个会话，裁决就按那个会话送。
	interactionOwners map[string]string
	// lastWindowIssue 是上一次已经上报过的读面窗口异常签名（mu 保护）。窗口
	// 出洞/接缝重建只在签名变化时经 report 记一次，不随每次快照刷屏。
	lastWindowIssue string
	// attachFlights 是 attach RPC 的 per-(会话,书签,noWake) 在途合并表（mu 保护）。
	// 锁只保护表，不跨 RPC：相同挂接参数的并发快照/同步共享一次 Attach，等
	// done 通道而不是等 v.mu。
	attachFlights map[string]*attachFlight
	// emptyDrafts 记录由 driverDraft 铸造、尚未提交过任何输入的未物化空草稿
	// （mu 保护）。它们是可回收的"纯空 draft"：离开视图后由 lifecycle.EvictSession
	// 安全释放宿主（不删记录），首次提交成功后清除。
	emptyDrafts map[string]bool
	// deferredReads 是 emptyDrafts 的子集：快照对它们跳过会经 hub
	// invokeOwner→Wake 拉起 sessiond 的附加读面（account.list /
	// workspace.read(catalog)）。初始普通空草稿没有项目可显示，跳过才不会在
	// 启动时多养空闲宿主；一旦绑定工作区或写过项目（首次提交前就要显示项目
	// chip），就只保留 emptyDrafts 的回收资格、移出 deferredReads 正常读取。
	deferredReads map[string]bool
	// lifecycle 用于回收离开视图的纯空草稿宿主（session.evict，只释放驻留不删
	// 记录）；由 DriverDependencies 注入，直接构造的测试替身可为 nil。
	lifecycle port.SessionLifecycle

	// 附加只读读面的结果缓存（P1-5）。cacheMu 独立于 mu：它只保护短临界区，
	// 不参与 v.mu 的锁序，也绝不在持有它时做 RPC。
	cacheMu      sync.Mutex
	cacheGen     uint64
	cacheEntries map[string]readCacheEntry
	cacheFlights map[string]*readCacheFlight
}

// noteInteractionOwnerLocked 记下一张待批卡属于哪个会话（调用方持有 v.mu）。
//
// 只记事实（板上回执里的 session_id），不猜：没有会话号或没有卡就不记。
func (v *DriverView) noteInteractionOwnerLocked(sessionID string, interaction *protocol.Interaction) {
	if v == nil || interaction == nil || interaction.ID == "" || sessionID == "" {
		return
	}
	if v.interactionOwners == nil {
		v.interactionOwners = map[string]string{}
	}
	v.interactionOwners[interaction.ID] = sessionID
}

// interactionOwner 返回待批卡的开卡会话；不知道时返回空串（调用方回退视图会话）。
func (v *DriverView) interactionOwner(id string) string {
	if v == nil || id == "" {
		return ""
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.interactionOwners[id]
}

// sessionBookmark 是一个会话的挂接书签（字段语义见 DriverView.bookmarks）。
type sessionBookmark struct {
	hostEpoch   uint64
	watermark   uint64
	lastAttempt time.Time
	failed      bool
}

// attachFlight 是一次进行中的 attach RPC（单飞）。字段在 close(done) 之前写入，
// 等待方在 <-done 之后读取，天然有 happens-before。
type attachFlight struct {
	done       chan struct{}
	attachment port.Attachment
	err        error
}

type readCacheEntry struct {
	value any
	at    time.Time
}

type readCacheFlight struct {
	done  chan struct{}
	value any
	err   error
}

// readSurfaceCacheTTL 是附加只读读面结果的 TTL 上界。缓存在会话切换、显式
// 失效（Bridge 关键事件）与写入后立即作废；TTL 只兜底外部进程引起的漂移。
var readSurfaceCacheTTL = time.Second

// emptyDraftEvictTimeout 限制回收旧空草稿宿主的 session.evict 预算：它只是
// 释放空闲驻留，不应把新建/切换会话的响应无限挂住。
const emptyDraftEvictTimeout = 5 * time.Second

// InvalidateReadCaches 作废附加只读读面缓存（事件/显式失效入口）。在途 load
// 仍会把结果交给等待它的调用方，但不会再写回缓存（代际已推进）。
func (v *DriverView) InvalidateReadCaches() {
	if v == nil {
		return
	}
	v.cacheMu.Lock()
	v.cacheGen++
	v.cacheEntries = nil
	v.cacheFlights = nil
	v.cacheMu.Unlock()
}

func (v *DriverView) cachedRead(ctx context.Context, key string, load func() (any, error)) (any, error) {
	if v == nil {
		return load()
	}
	v.cacheMu.Lock()
	if entry, ok := v.cacheEntries[key]; ok && time.Since(entry.at) < readSurfaceCacheTTL {
		value := entry.value
		v.cacheMu.Unlock()
		return value, nil
	}
	if flight, ok := v.cacheFlights[key]; ok {
		v.cacheMu.Unlock()
		select {
		case <-flight.done:
			return flight.value, flight.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	gen := v.cacheGen
	flight := &readCacheFlight{done: make(chan struct{})}
	if v.cacheFlights == nil {
		v.cacheFlights = map[string]*readCacheFlight{}
	}
	v.cacheFlights[key] = flight
	v.cacheMu.Unlock()

	value, err := load()

	v.cacheMu.Lock()
	if v.cacheGen == gen {
		if err == nil {
			if v.cacheEntries == nil {
				v.cacheEntries = map[string]readCacheEntry{}
			}
			v.cacheEntries[key] = readCacheEntry{value: value, at: time.Now()}
		} else {
			delete(v.cacheEntries, key)
		}
	}
	if v.cacheFlights[key] == flight {
		delete(v.cacheFlights, key)
	}
	flight.value = value
	flight.err = err
	v.cacheMu.Unlock()
	close(flight.done)
	return value, err
}

func (v *DriverView) markEmptyDraft(sessionID string) {
	if v == nil || sessionID == "" {
		return
	}
	v.mu.Lock()
	if v.emptyDrafts == nil {
		v.emptyDrafts = map[string]bool{}
	}
	v.emptyDrafts[sessionID] = true
	v.mu.Unlock()
}

// markDeferredEmptyDraft 记录"普通未绑定空草稿"：既可回收，也跳过会唤醒宿主的
// 附加读面（启动首帧不得拉起 sessiond）。
func (v *DriverView) markDeferredEmptyDraft(sessionID string) {
	if v == nil || sessionID == "" {
		return
	}
	v.mu.Lock()
	if v.emptyDrafts == nil {
		v.emptyDrafts = map[string]bool{}
	}
	if v.deferredReads == nil {
		v.deferredReads = map[string]bool{}
	}
	v.emptyDrafts[sessionID] = true
	v.deferredReads[sessionID] = true
	v.mu.Unlock()
}

// clearEmptyDraft 把会话从"空草稿"标记里移除（显式恢复/提交成功后）。
func (v *DriverView) clearEmptyDraft(sessionID string) {
	if v == nil {
		return
	}
	v.mu.Lock()
	delete(v.emptyDrafts, sessionID)
	delete(v.deferredReads, sessionID)
	v.mu.Unlock()
}

// clearDeferredReads 让空草稿恢复附加读面读取（绑定工作区/登记项目后需要显示
// 项目 chip 与账户目录），但仍保留其可回收资格直到首次提交。
func (v *DriverView) clearDeferredReads(sessionID string) {
	if v == nil || sessionID == "" {
		return
	}
	v.mu.Lock()
	delete(v.deferredReads, sessionID)
	v.mu.Unlock()
}

// noteSessionSubmitted 在目标会话收到输入/提交成功后调用：它不再是被动空草稿，
// 附加只读读面恢复读取；会话目录也可能因此变化，缓存一并失效；同时把其它
// 遗留的纯空草稿宿主安全收起（不删记录）。
func (v *DriverView) noteSessionSubmitted(ctx context.Context, sessionID string) {
	if v == nil {
		return
	}
	v.mu.Lock()
	delete(v.emptyDrafts, sessionID)
	delete(v.deferredReads, sessionID)
	v.mu.Unlock()
	v.InvalidateReadCaches()
	v.retireOtherEmptyDrafts(ctx, v.lifecycle, sessionID)
}

func (v *DriverView) isEmptyDraft(sessionID string) bool {
	if v == nil || sessionID == "" {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.emptyDrafts[sessionID]
}

// shouldDeferReads 报告该空草稿是否仍处于"跳过唤醒读面"的启动延迟态。
func (v *DriverView) shouldDeferReads(sessionID string) bool {
	if v == nil || sessionID == "" {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.deferredReads[sessionID]
}

// retireEmptyDraft 用 session.evict 释放一个离开视图的纯空草稿宿主：只释放驻留、
// 不删会话记录（侧栏仍可见）；淘汰成功后才撤掉回收/延迟标记与书签。失败保留标记，
// 留给下一次切换/提交重试。
func (v *DriverView) retireEmptyDraft(ctx context.Context, lifecycle port.SessionLifecycle, sessionID string) {
	if v == nil || lifecycle == nil || sessionID == "" {
		return
	}
	v.mu.Lock()
	tracked := v.emptyDrafts[sessionID]
	v.mu.Unlock()
	if !tracked {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	evictCtx, cancel := context.WithTimeout(ctx, emptyDraftEvictTimeout)
	defer cancel()
	if _, err := lifecycle.EvictSession(evictCtx, sessionID); err != nil {
		return
	}
	v.mu.Lock()
	delete(v.emptyDrafts, sessionID)
	delete(v.deferredReads, sessionID)
	delete(v.bookmarks, sessionID)
	v.mu.Unlock()
}

// retireOtherEmptyDrafts 收起除 keepSessionID 之外所有仍被跟踪的纯空草稿宿主。
func (v *DriverView) retireOtherEmptyDrafts(ctx context.Context, lifecycle port.SessionLifecycle, keepSessionID string) {
	if v == nil || lifecycle == nil {
		return
	}
	v.mu.Lock()
	candidates := make([]string, 0, len(v.emptyDrafts))
	for sessionID := range v.emptyDrafts {
		if sessionID != "" && sessionID != keepSessionID {
			candidates = append(candidates, sessionID)
		}
	}
	v.mu.Unlock()
	for _, sessionID := range candidates {
		v.retireEmptyDraft(ctx, lifecycle, sessionID)
	}
}

// SessionID 读当前视图会话（驱动本地状态；回调闭包用）。
func (v *DriverView) SessionID() string {
	if v == nil {
		return ""
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.view.SessionID()
}

// Select 把视图切到某个会话（清空已翻的旧页：换了会话，旧页不是这个会话的事实）。
func (v *DriverView) Select(sessionID string) {
	if v == nil {
		return
	}
	v.mu.Lock()
	previous := v.view.SessionID()
	v.view.Select(sessionID)
	v.mu.Unlock()
	if previous != sessionID {
		v.InvalidateReadCaches()
		// 离开一个纯空草稿：释放它可能已被写操作唤醒的宿主（不删会话记录）。
		if previous != "" {
			v.retireEmptyDraft(context.Background(), v.lifecycle, previous)
		}
	}
}

func (v *DriverView) setInputSuggestions(suggestions []dto.Suggestion) {
	if v == nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.inputSuggestions = append(v.inputSuggestions[:0], suggestions...)
}

func (v *DriverView) InputSuggestions() []dto.Suggestion {
	if v == nil {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]dto.Suggestion(nil), v.inputSuggestions...)
}

// guiWorkspaceWriteActions 代理工作区写面：写操作成功会改变工作区/绑定事实，
// 因此作废附加读面缓存；同时把目标会话从"启动延迟读"状态移出，让首次提交前
// 的快照也能显示项目 chip / 账户目录。只做这一件 GUI 侧衔接，不复制业务逻辑。
type guiWorkspaceWriteActions struct {
	port.WorkspaceWriteActions
	view *DriverView
}

func (a *guiWorkspaceWriteActions) noteMutation(sessionID string, activateReads bool) {
	if a.view == nil {
		return
	}
	if activateReads {
		a.view.clearDeferredReads(sessionID)
	}
	a.view.InvalidateReadCaches()
}

func (a *guiWorkspaceWriteActions) CreateWorkspaceFor(ctx context.Context, sessionID, name, rootPath, gitRemote string) error {
	if err := a.WorkspaceWriteActions.CreateWorkspaceFor(ctx, sessionID, name, rootPath, gitRemote); err != nil {
		return err
	}
	a.noteMutation(sessionID, true)
	return nil
}

func (a *guiWorkspaceWriteActions) BindWorkspaceFor(ctx context.Context, sessionID, workspaceID string) error {
	if err := a.WorkspaceWriteActions.BindWorkspaceFor(ctx, sessionID, workspaceID); err != nil {
		return err
	}
	a.noteMutation(sessionID, true)
	return nil
}

func (a *guiWorkspaceWriteActions) UnbindWorkspaceFor(ctx context.Context, sessionID string) error {
	if err := a.WorkspaceWriteActions.UnbindWorkspaceFor(ctx, sessionID); err != nil {
		return err
	}
	a.noteMutation(sessionID, false)
	return nil
}

func (a *guiWorkspaceWriteActions) CreateWorkspacesFor(ctx context.Context, sessionID string, requests []dto.WorkspaceCreateRequest) (dto.WorkspaceCreateBatchResult, error) {
	result, err := a.WorkspaceWriteActions.CreateWorkspacesFor(ctx, sessionID, requests)
	if err != nil {
		return dto.WorkspaceCreateBatchResult{}, err
	}
	a.noteMutation(sessionID, true)
	return result, nil
}

// DriverDependencies 把七格端口折成 GUI 的 `Dependencies`。
//
// 返回值第二项是驱动侧视图状态（`Select`/`SessionID`）：装配处要把它交给"选中会话"
// 的那条路径（同理，`Resume` 成功后也由这里改视图会话）。
func DriverDependencies(ports DriverPortSet, opts DriverOptions) (Dependencies, *DriverView) {
	driverID := strings.TrimSpace(opts.DriverID)
	if driverID == "" {
		driverID = "seelex-gui"
	}
	view := &DriverView{
		driverID:  driverID,
		reads:     ports.Reads,
		report:    opts.Report,
		bookmarks: map[string]*sessionBookmark{},
		lifecycle: ports.Lifecycle,
	}
	// Reads 直读口（v26）：面板类读数（Dot 看板）不走 DriverView 的选中会话缓存。
	var directReads port.Reads = newUnwiredReads()
	if ports.Reads != nil {
		directReads = ports.Reads
	}
	view.view.Select(opts.InitialSessionID)
	goals := port.Goals(newUnwiredGoals())
	if ports.GoalActions != nil {
		goals = &driverGoals{view: view, actions: ports.GoalActions}
	}
	toolRecords := port.ToolRecords(newUnwiredToolRecords())
	if ports.ToolRecordActions != nil {
		toolRecords = &driverToolRecords{view: view, actions: ports.ToolRecordActions}
	}
	references := port.References(newUnwiredReferences())
	if ports.ReferenceActions != nil {
		references = &driverReferences{view: view, actions: ports.ReferenceActions}
	}
	roleSessions := port.RoleSessionReader(newUnwiredRoleSessions())
	if ports.RoleSessionActions != nil {
		roleSessions = &driverRoleSessions{actions: ports.RoleSessionActions}
	}
	accounts := port.Accounts(newUnwiredAccounts())
	if ports.AccountViewActions != nil || ports.AccountActions != nil {
		accounts = &driverAccounts{
			view: view, actions: ports.AccountViewActions, writeActions: ports.AccountActions,
		}
	}
	var workspaceWriteActions port.WorkspaceWriteActions
	if ports.WorkspaceWriteActions != nil {
		workspaceWriteActions = &guiWorkspaceWriteActions{
			WorkspaceWriteActions: ports.WorkspaceWriteActions, view: view,
		}
	}
	workspaceCatalog := port.WorkspaceCatalog(newUnwiredWorkspaceCatalog())
	if ports.WorkspaceReadActions != nil {
		workspaceCatalog = &driverWorkspaceCatalog{
			view: view, actions: ports.WorkspaceReadActions, writeActions: workspaceWriteActions,
		}
	}
	queue := port.Queue(newUnwiredQueue())
	if ports.Queue != nil {
		queue = ports.Queue
	}
	messageEdit := port.MessageEdit(newUnwiredMessageEdit())
	if ports.MessageEdit != nil {
		messageEdit = ports.MessageEdit
	}
	conversation := port.ConversationSessions(newUnwiredConversation())
	var conversationOwner port.ConversationSessions
	if ports.Conversation != nil {
		conversation = ports.Conversation
		conversationOwner = ports.Conversation
	}
	historySearch := port.HistorySearch(newUnwiredHistorySearch())
	if ports.HistorySearchActions != nil {
		historySearch = &driverHistorySearch{view: view, actions: ports.HistorySearchActions}
	}
	switches := port.Switches(newUnwiredSwitches())
	if ports.SwitchActions != nil {
		switches = &driverSwitches{view: view, actions: ports.SwitchActions}
	}
	roleSettings := port.RoleSettings(newUnwiredRoleSettings())
	if ports.RoleSettings != nil {
		roleSettings = ports.RoleSettings
	}
	workspaceActions := port.WorkspaceActions(newUnwiredWorkspaceActions())
	if workspaceWriteActions != nil {
		workspaceActions = &driverWorkspaceActions{view: view, actions: workspaceWriteActions}
	}
	composer := port.ComposerMedia(newUnwiredComposerMedia())
	if ports.MediaActions != nil {
		composer = &driverComposerMedia{actions: ports.MediaActions}
	}
	workItems := port.WorkItems(newUnwiredWorkItems())
	if ports.WorkItemActions != nil {
		workItems = &driverWorkItems{view: view, actions: ports.WorkItemActions}
	}
	schedules := port.ScheduledTasks(newUnwiredSchedules())
	if ports.ScheduledTaskActions != nil {
		schedules = &driverScheduledTasks{view: view, actions: ports.ScheduledTaskActions}
	}
	// Dot 面（v26）：数据根级实体，无会话门——读/写直接转发（缺端口走 unwired）。
	dots := port.Dots(newUnwiredDots())
	if ports.Dots != nil {
		dots = ports.Dots
	}
	dotActions := port.DotActions(newUnwiredDotActions())
	if ports.DotActions != nil {
		dotActions = &dotActionsBridge{actions: ports.DotActions}
	}
	dotPointers := port.DotPointers(newUnwiredDotPointers())
	if ports.DotPointers != nil {
		dotPointers = ports.DotPointers
	}
	// v30 M4/S19 的两条只读面：右栏三页的数据源。它们曾经**没有**经过这张装配表
	// ——Bridge 上直接 deref deps.DotTaskBoard/DotChatSessions，真 GUI 一点开
	// 「群聊 Todo / Dot Todo」就 nil panic（2026-11-30 用户旅程验收首跑实测）。
	// 缺端口时走 unwired（点名 dot.dispatch.list / dot.chat.list），不许 nil deref。
	dotTaskBoard := port.DotTaskBoard(newUnwiredDotTaskBoard())
	if ports.DotTaskBoard != nil {
		dotTaskBoard = ports.DotTaskBoard
	}
	dotChatSessions := port.DotChatSessions(newUnwiredDotChatSessions())
	if ports.DotChatSessions != nil {
		dotChatSessions = ports.DotChatSessions
	}
	// v30 M4/D11：提示词优化面。与上面两格同一次事故（装配表漏搬，Bridge 直接
	// deref）——三处「优化」入口点下去都会 nil panic。缺端口走 unwired。
	promptOptimizer := port.PromptOptimizer(newUnwiredPromptOptimizer())
	if ports.PromptOptimizer != nil {
		promptOptimizer = ports.PromptOptimizer
	}
	telemetry := port.Telemetry(newUnwiredTelemetry())
	if ports.Telemetry != nil {
		telemetry = ports.Telemetry
	}
	sessionSubmit := SessionSubmitter(&driverSessionSubmit{
		view: view, turns: ports.Turns, conversation: conversationOwner,
		raw: ports.SessionSubmitter,
	})
	// A raw SessionSubmitter is usually the hub client's turn.on compatibility
	// surface. When conversation.chat is wired, it must lose: turn.on bypasses
	// Application draft materialization, workspace binding, queueing, title
	// persistence and the semantic tool-event stream.
	if ports.SessionSubmitter != nil && conversationOwner == nil {
		sessionSubmit = ports.SessionSubmitter
	}
	fork := SessionForker(newUnwiredSessionFork())
	if ports.SessionForker != nil {
		fork = ports.SessionForker
	}
	deleter := SessionDeleter(newUnwiredSessionDelete())
	if ports.SessionDeleter != nil {
		deleter = ports.SessionDeleter
	}
	archiver := SessionArchiver(newUnwiredSessionArchive())
	if ports.SessionArchiver != nil {
		archiver = ports.SessionArchiver
	}
	meta := SessionMetaWriter(&driverSessionMeta{lifecycle: ports.Lifecycle})
	if ports.SessionMetaWriter != nil {
		meta = ports.SessionMetaWriter
	}
	var observations port.Observations
	if ports.Observations != nil {
		observations = &driverObservations{base: ports.Observations, driverID: driverID}
	}

	// 草稿入口只有一份实现（driverDraft.Begin）：ViewSnapshot 的启动兜底与
	// Dependencies.Draft（新建会话按钮）共用同一实例。
	draft := &driverDraft{view: view, lifecycle: ports.Lifecycle}

	return Dependencies{
		// —— 已接：板上有方法，形状对得上（适配器只做投影/本地状态）——
		ViewSnapshot: &driverViewSnapshot{
			view: view, accounts: ports.AccountViewActions,
			catalog: ports.Catalog, lifecycle: ports.Lifecycle,
			draft: draft, workspace: ports.WorkspaceReadActions,
			subagents: ports.Subagents,
		},
		History:        &driverHistory{view: view},
		EventReads:     ports.EventReads,
		Reads:          directReads,
		SessionCatalog: &driverSessionCatalog{view: view, catalog: ports.Catalog},
		SessionSubmit:  sessionSubmit,
		Submission: &driverSubmission{
			view: view, turns: ports.Turns, conversation: conversationOwner,
		},
		Turn:         &driverTurn{view: view, turns: ports.Turns, report: opts.Report},
		Interaction:  &driverInteraction{view: view, answers: ports.Answers},
		Resume:       &driverResume{view: view, lifecycle: ports.Lifecycle},
		Meta:         meta,
		Observations: observations,
		Residency:    ports.Residency,

		// —— 未接：板上没有这条 RPC（桩见 driver_stubs.go，文案点名缺哪个端口）——
		Accounts:          accounts,
		Switches:          switches,
		Goals:             goals,
		RoleSettings:      roleSettings,
		Completion:        &driverCompletion{view: view},
		Prompts:           newUnwiredPrompts(),
		Perf:              newUnwiredPerf(),
		MessageEdit:       messageEdit,
		Queue:             queue,
		Conversation:      conversation,
		HistorySearch:     historySearch,
		References:        references,
		WorkspaceCatalog:  workspaceCatalog,
		WorkspaceActions:  workspaceActions,
		Composer:          composer,
		Schedules:         schedules,
		Dots:              dots,
		DotTaskBoard:      dotTaskBoard,
		DotChatSessions:   dotChatSessions,
		PromptOptimizer:   promptOptimizer,
		Telemetry:         telemetry,
		ToolCapabilities:  ports.ToolCapabilities,
		BrowserProjection: ports.BrowserProjection,
		DotActions:        dotActions,
		DotPointers:       dotPointers,
		WorkItems:         workItems,
		Subagents:         newUnwiredSubagentInspector(),
		RoleSessions:      roleSessions,
		ToolRecords:       toolRecords,
		Draft:             draft,
		Fork:              fork,
		Delete:            deleter,
		Archive:           archiver,
	}, view
}

// driverObservations 给 GUI 的观察者注册补上驱动身份。
//
// `observer.register` 的 observer_id / driver_id 都是板侧必填；GUI 的视图流只声明
// 订阅范围与本帧容量，不知道连接在 hello 时用的身份。TUI 与 headless 都在各自的
// 装配器里补这两格；GUI 也必须在同一层补，不能把空值透传给 hubclient——那会让注册
// 被拒，Bridge 退到只推一次 resync.required 的死流，界面看起来能发但收不到后续消息。
type driverObservations struct {
	base     port.Observations
	driverID string
}

func (d *driverObservations) Observe(ctx context.Context, options port.ObservationOptions) (<-chan port.Push, error) {
	if options.ObserverID == "" {
		options.ObserverID = d.driverID
	}
	if options.DriverID == "" {
		options.DriverID = d.driverID
	}
	if options.Kind == "" {
		options.Kind = "gui"
	}
	return d.base.Observe(ctx, options)
}

func (d *driverObservations) Ack(ctx context.Context, cursors map[string]uint64) error {
	return d.base.Ack(ctx, cursors)
}

func (d *driverObservations) Unobserve(ctx context.Context) error {
	releaser, ok := d.base.(interface {
		Unobserve(context.Context) error
	})
	if !ok {
		return nil
	}
	return releaser.Unobserve(ctx)
}

// ── ViewSnapshot：`session.snapshot` → `protocol.Snapshot` 的有损投影 ──────────

type driverViewSnapshot struct {
	view      *DriverView
	accounts  port.AccountViewActions
	catalog   port.Catalog
	lifecycle port.SessionLifecycle
	draft     DraftStarter
	workspace port.WorkspaceReadActions
	// subagents 是 `execution.subagent_list` 读面（nil = 老板子/未装配，快照
	// 不产出 `runtime.subagent_lists`，代理树按空树渲染）。
	subagents port.Subagents
}

var _ ViewSnapshot = (*driverViewSnapshot)(nil)

// InvalidateReadCaches 是事件失效入口（Bridge relay 在目录/工作区/账号类关键
// 事件到达时经可选接口调用）：附加读面缓存必须作废，下一次快照重新读取。
func (a *driverViewSnapshot) InvalidateReadCaches() {
	if a != nil && a.view != nil {
		a.view.InvalidateReadCaches()
	}
}

func (a *driverViewSnapshot) Snapshot(ctx context.Context) (protocol.Snapshot, error) {
	if a.view == nil || a.view.reads == nil {
		return protocol.Snapshot{}, errors.New("gui: split 形态下没有 session.snapshot 读面（端口缺失）")
	}
	a.ensureViewSession(ctx)
	snapshot, sessionID, err := a.view.snapshotWithSession(ctx)
	if err != nil {
		return protocol.Snapshot{}, err
	}
	// 普通未绑定空草稿仍处于"启动延迟读"态：account.list / execution.subagent_list
	// 读的是**会话宿主里的运行态**，走 hub.invokeOwner→Wake 会在 GUI 启动时多拉起
	// 一个空闲 sessiond 宿主，因此跳过。**workspace.read(catalog) 不在这里跳过**：
	// 它是板侧持久事实（项目清单 + 会话→工作区绑定表），hub 自己答（不触达 Wake，
	// 见 application/hub/server 的 workspaceCatalogSource），跳过它会让冷启动首帧
	// 丢掉全部分组依据、整屏会话折进「未关联会话」。带 workspace 绑定或写过项目的
	// 草稿不在 deferredReads 里，照常读取。
	deferReads := a.view.shouldDeferReads(sessionID)

	var wg sync.WaitGroup
	var accountsResult struct {
		value []protocol.AccountInfo
		err   error
	}
	var sessionsResult struct {
		value []protocol.SessionInfo
		err   error
	}
	var workspaceResult struct {
		value port.WorkspaceCatalogSnapshot
		err   error
	}
	var subagentsResult struct {
		lists   []json.RawMessage
		reports []string
	}
	if a.accounts != nil && !deferReads {
		wg.Add(1)
		go func() {
			defer wg.Done()
			accountsResult.value, accountsResult.err = a.loadAccounts(ctx, sessionID)
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		sessionsResult.value, sessionsResult.err = a.loadSessions(ctx)
	}()
	if a.workspace != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			workspaceResult.value, workspaceResult.err = a.loadWorkspaceCatalog(ctx, sessionID)
		}()
	}
	if a.subagents != nil && strings.TrimSpace(sessionID) != "" && !deferReads {
		wg.Add(1)
		go func() {
			defer wg.Done()
			subagentsResult.lists, subagentsResult.reports = a.loadSubagentLists(ctx, sessionID)
		}()
	}
	wg.Wait()

	// 下面按固定顺序写回与上报：report 通道不要求并发安全，失败文案与既有顺序一致。
	if a.accounts != nil && !deferReads {
		if accountsResult.err != nil {
			if a.view.report != nil {
				a.view.report("account.list 失败（账户面板按空处理，不代表没有账户）：" + accountsResult.err.Error())
			}
		} else {
			snapshot.Runtime.Accounts = accountsResult.value
		}
	}
	// The desktop snapshot is the single rendering baseline. Split reads the
	// conversation through session.snapshot, while the session tree comes from
	// session.list; both must be assembled here before the renderer receives its
	// first snapshot or the sidebar renders an empty tree.
	if sessionsResult.err != nil {
		if a.view.report != nil {
			a.view.report("session.list 失败（目录按空处理，不代表板上没有会话）：" + sessionsResult.err.Error())
		}
	} else {
		snapshot.Sessions = sessionsResult.value
	}
	if a.workspace != nil {
		if workspaceResult.err != nil {
			if a.view.report != nil {
				a.view.report("workspace.read(catalog) 失败（工作区面板按空处理，不代表没有项目）：" + workspaceResult.err.Error())
			}
		} else {
			snapshot.Workspaces = workspaceResult.value.Workspaces
			snapshot.SessionWorkspaces = workspaceResult.value.SessionWorkspaces
			snapshot.CurrentWorkspace = workspaceResult.value.CurrentWorkspace
		}
	}
	a.view.setInputSuggestions(snapshot.Runtime.InputSuggestions)
	// 代理树是**派生读面**：它读失败不能拖垮整份快照（否则一次子代理读抖动会把
	// 整个界面打成空白）。collectSubagentLists 返回逐层上报文案，这里统一交给
	// report 通道并保留已有回执。
	if a.subagents != nil && strings.TrimSpace(sessionID) != "" && !deferReads {
		snapshot.Runtime.SubagentLists = subagentsResult.lists
		if a.view.report != nil {
			for _, message := range subagentsResult.reports {
				a.view.report(message)
			}
		}
	}
	return snapshot, nil
}

func (a *driverViewSnapshot) loadAccounts(ctx context.Context, sessionID string) ([]protocol.AccountInfo, error) {
	value, err := a.view.cachedRead(ctx, "accounts:"+sessionID, func() (any, error) {
		return a.accounts.ListAccountsFor(ctx, sessionID)
	})
	if err != nil {
		return nil, err
	}
	accounts, _ := value.([]protocol.AccountInfo)
	return append([]protocol.AccountInfo(nil), accounts...), nil
}

func (a *driverViewSnapshot) loadSessions(ctx context.Context) ([]protocol.SessionInfo, error) {
	value, err := a.view.cachedRead(ctx, "sessions", func() (any, error) {
		if a.catalog == nil {
			return nil, errors.New("session.list 不可用：split 形态下没有 Catalog 端口")
		}
		summaries, err := a.catalog.ListSessions(ctx)
		if err != nil {
			return nil, err
		}
		return projectSessionSummaries(summaries), nil
	})
	if err != nil {
		return nil, err
	}
	sessions, _ := value.([]protocol.SessionInfo)
	return append([]protocol.SessionInfo(nil), sessions...), nil
}

func (a *driverViewSnapshot) loadWorkspaceCatalog(ctx context.Context, sessionID string) (port.WorkspaceCatalogSnapshot, error) {
	value, err := a.view.cachedRead(ctx, "workspace:"+sessionID, func() (any, error) {
		return a.workspace.WorkspaceCatalogFor(ctx, sessionID)
	})
	if err != nil {
		return port.WorkspaceCatalogSnapshot{}, err
	}
	catalog, _ := value.(port.WorkspaceCatalogSnapshot)
	return catalog, nil
}

type subagentListCacheValue struct {
	lists   []json.RawMessage
	reports []string
}

func (a *driverViewSnapshot) loadSubagentLists(ctx context.Context, rootSessionID string) ([]json.RawMessage, []string) {
	value, err := a.view.cachedRead(ctx, "subagents:"+rootSessionID, func() (any, error) {
		lists, reports := a.collectSubagentLists(ctx, rootSessionID)
		return subagentListCacheValue{lists: lists, reports: reports}, nil
	})
	if err != nil {
		return nil, []string{fmt.Sprintf(
			"execution.subagent_list 失败（代理树按已有部分渲染，不代表该会话没有下级）：session=%s：%v",
			rootSessionID, err)}
	}
	result, _ := value.(subagentListCacheValue)
	return append([]json.RawMessage(nil), result.lists...), append([]string(nil), result.reports...)
}

// subagentListMaxDepth 是代理树回执的读取层数上限：根会话 1 层 + 两级下级。
// 上限落在驱动侧是因为它是**展示深度**，不是领域事实；没有上限时一条环状
// 拓扑（或错误的 parent 指向）会让快照无限递归。
const subagentListMaxDepth = 3

// collectSubagentLists 递归读取 `execution.subagent_list` 回执（广度优先）。
//
// 读法只有一份：`port.Subagents.SubagentList`（hubclient 已上线），本方法只负责
// 遍历与去重，不复制任何 hub 读逻辑。每一层最多 3 层、同一会话只读一次（visited），
// 任一调用失败产出一行 report 文案后继续——已取到的回执原样保留。
func (a *driverViewSnapshot) collectSubagentLists(ctx context.Context, rootSessionID string) ([]json.RawMessage, []string) {
	if a.subagents == nil || strings.TrimSpace(rootSessionID) == "" {
		return []json.RawMessage{}, []string{}
	}
	visited := map[string]bool{rootSessionID: true}
	frontier := []string{rootSessionID}
	var lists []json.RawMessage
	var reports []string
	for depth := 0; depth < subagentListMaxDepth && len(frontier) > 0; depth++ {
		var next []string
		for _, sessionID := range frontier {
			result, err := a.subagents.SubagentList(ctx, sessionID)
			if err != nil {
				reports = append(reports, fmt.Sprintf(
					"execution.subagent_list 失败（代理树按已有部分渲染，不代表该会话没有下级）：session=%s：%v",
					sessionID, err))
				continue
			}
			raw, marshalErr := json.Marshal(result)
			if marshalErr != nil {
				reports = append(reports, fmt.Sprintf(
					"execution.subagent_list 回执无法序列化（代理树跳过该会话）：session=%s：%v",
					sessionID, marshalErr))
				continue
			}
			lists = append(lists, raw)
			for _, summary := range result.Subsessions {
				child := strings.TrimSpace(summary.SessionID)
				if child == "" || visited[child] {
					continue
				}
				visited[child] = true
				next = append(next, child)
			}
		}
		frontier = next
	}
	return lists, reports
}

// driverCompletion applies the shared input policy to the completion catalog
// carried by the authoritative sessiond snapshot. Filtering is local; the
// catalog itself stays owned by the sessiond Application.
type driverCompletion struct {
	view *DriverView
}

var _ Completion = (*driverCompletion)(nil)

func (completion *driverCompletion) Suggestions(_ context.Context, value string) ([]dto.Suggestion, error) {
	if completion == nil || completion.view == nil {
		return nil, errors.New("gui: completion view is not assembled")
	}
	return dto.FilterSuggestions(value, completion.view.InputSuggestions()), nil
}

type emptyViewDraftStarter interface {
	BeginIfEmpty(ctx context.Context) error
}

// ensureViewSession 在 GUI 启动还没有本地选择时进入一个**新草稿会话**（与
// 新建会话按钮同一条 driverDraft.Begin 序列），而不是唤醒最近活跃的历史会话。
// 旧兜底按 LastActiveAt 挑最新行并 resume，结果是"重启后总是回到上一次退出
// 时的会话"；用户口径是重启即新会话——历史会话留在侧栏目录里，由用户显式
// 恢复（session.list 只供候选展示，不再决定初始视图）。Begin 失败（如板上
// 不可达）时保持空视图并上报，下一次快照重试。
func (a *driverViewSnapshot) ensureViewSession(ctx context.Context) {
	if a.view.SessionID() != "" || a.draft == nil {
		return
	}
	var err error
	if emptyDraft, ok := a.draft.(emptyViewDraftStarter); ok {
		err = emptyDraft.BeginIfEmpty(ctx)
	} else {
		err = a.draft.Begin(ctx)
	}
	if err != nil {
		if a.view.report != nil {
			a.view.report("启动进入新会话失败（保持空视图，下一次快照重试）：" + err.Error())
		}
	}
}

// snapshotMaxAttempts 限制"读取期间视图会话/书签被并发推进"时的重试次数：
// 正常只跑一轮；重试有界，避免会话被反复切换时无限空转。
const snapshotMaxAttempts = 4

// attachWithFlight 以 (会话,书签,noWake) 为键做 attach RPC 的在途合并（singleflight）。
// v.mu 只覆盖表操作，绝不跨 RPC 持有：等待同一次挂接的调用方等 done 通道。
func (v *DriverView) attachWithFlight(
	ctx context.Context,
	attacher port.Attacher,
	sessionID string,
	afterSeq, knownEpoch uint64,
	limit int,
	noWake bool,
) (port.Attachment, error) {
	key := fmt.Sprintf("%s|%d|%d|%d|%t", sessionID, afterSeq, knownEpoch, limit, noWake)
	v.mu.Lock()
	if v.attachFlights == nil {
		v.attachFlights = map[string]*attachFlight{}
	}
	if flight := v.attachFlights[key]; flight != nil {
		v.mu.Unlock()
		select {
		case <-flight.done:
			return flight.attachment, flight.err
		case <-ctx.Done():
			return port.Attachment{}, ctx.Err()
		}
	}
	flight := &attachFlight{done: make(chan struct{})}
	v.attachFlights[key] = flight
	v.mu.Unlock()

	attachment, err := attacher.Attach(ctx, sessionID, afterSeq, knownEpoch, limit, noWake)

	v.mu.Lock()
	flight.attachment = attachment
	flight.err = err
	if v.attachFlights[key] == flight {
		delete(v.attachFlights, key)
	}
	v.mu.Unlock()
	close(flight.done)
	return attachment, err
}

// snapshot 读一次板上快照，并把 `LoadMoreHistory` 已拼进来的更早页接在前面。
//
// 每次调用都重新读板（新内容能看见），但**保留已翻出来的旧页**——否则用户点一次
// "加载更多"下一页就被下一次刷新抹掉，界面上会表现为"翻不动"。
//
// 锁协议（P0-1）：三段式——锁内取当前会话/书签快照，释放 v.mu 执行跨进程 RPC
// （attacher.Attach / Reads.Snapshot），返回后重新加锁校验会话与书签代际再写入。
// 旧实现把整段 RPC 包在 v.mu 里，导致并发 Snapshot、Select 与 5s 后台书签同步
// 全部在锁上排队；现在 RPC 期间 v.mu 可自由获取。
func (v *DriverView) snapshot(ctx context.Context) (protocol.Snapshot, error) {
	projected, _, err := v.snapshotWithSession(ctx)
	return projected, err
}

// snapshotWithSession 与 snapshot 同一份实现，并交回本次投影实际服务的会话 ID：
// ViewSnapshot 用它对附加读面做同一会话的补齐，避免快照返回后又切会话造成跨会话拼装。
func (v *DriverView) snapshotWithSession(ctx context.Context) (protocol.Snapshot, string, error) {
	for attempt := 0; attempt < snapshotMaxAttempts; attempt++ {
		v.mu.Lock()
		sessionID := v.view.SessionID()
		if sessionID == "" {
			v.mu.Unlock()
			return protocol.Snapshot{}, "", errors.New(
				"gui: 驱动侧还没有视图会话（视图会话是前端本地状态，split 形态下由 DriverView.Select 给出）")
		}
		reads := v.reads
		attacher, canAttach := reads.(port.Attacher)
		if !canAttach {
			v.mu.Unlock()
			snapshot, err := reads.Snapshot(ctx, sessionID, 0)
			if err != nil {
				return protocol.Snapshot{}, "", err
			}
			v.mu.Lock()
			if v.view.SessionID() != sessionID {
				v.mu.Unlock()
				continue
			}
			// 最新一页进门、更早段按它裁剪：规则在视图缓存里（boardview B6/B7），与 TUI 同一份。
			v.view.ApplySnapshot(snapshot)
			v.reportWindowAnomalyLocked(sessionID)
			projected := projectDriverSnapshot(snapshot, &v.view)
			v.noteInteractionOwnerLocked(sessionID, projected.Interaction)
			v.mu.Unlock()
			return projected, sessionID, nil
		}
		var afterSeq, knownEpoch uint64
		hadBookmark := false
		if bookmark := v.bookmarks[sessionID]; bookmark != nil {
			afterSeq, knownEpoch = bookmark.watermark, bookmark.hostEpoch
			hadBookmark = true
		}
		v.mu.Unlock()

		// B3：读面支持挂接时一律走 `session.attach`——一次带回基线 + 水位 + 补读页 +
		// 宿主期号，书签（B4）就地推进。旧 `session.snapshot` 只保留给没接 attach 的
		// 测试替身/旧装配（删除里程碑：读面全部具备 Attacher 后收掉，见
		// docs/2026-11-07-hot-session-attach/plan.md 兼容台账）。
		// 前台快照路径：noWake=false——用户正在看这个会话，宿主不在时必须照常唤醒。
		attachment, err := v.attachWithFlight(ctx, attacher, sessionID, afterSeq, knownEpoch, 0, false)
		if err != nil {
			// 会话已删除（hub 删除广播的另一半）：本地书签是派生缓存，随会话退场。
			// 后台同步与下次误访问都会干净地停在"会话不存在"，不留下永久退避。
			if errors.Is(err, port.ErrAttachSessionNotFound) {
				v.mu.Lock()
				delete(v.bookmarks, sessionID)
				v.mu.Unlock()
			}
			return protocol.Snapshot{}, "", err
		}

		v.mu.Lock()
		if v.view.SessionID() != sessionID {
			// Attach 在途时视图已切到别的会话：旧响应绝不写进新会话的缓存/书签，
			// 按当前视图会话重试。
			v.mu.Unlock()
			continue
		}
		currentBookmark := v.bookmarks[sessionID]
		bookmarkUnchanged := (currentBookmark == nil && !hadBookmark) ||
			(currentBookmark != nil && hadBookmark &&
				currentBookmark.hostEpoch == knownEpoch && currentBookmark.watermark == afterSeq)
		if !bookmarkUnchanged {
			// 书签在 RPC 期间被推进（并发的写回/同步路径）：只有"同生代且当前
			// 水位已覆盖本回执"才是可安全复用的等价/陈旧响应，直接返回当前窗口
			// 投影且不倒退书签；否则按最新书签重试。
			resultEpoch := attachment.HostEpoch
			resultWatermark := bookmarkWatermark(attachment)
			if currentBookmark != nil && attachment.Resync != resyncFull &&
				currentBookmark.hostEpoch == resultEpoch && currentBookmark.watermark >= resultWatermark {
				projected := projectDriverSnapshot(attachment.Snapshot, &v.view)
				v.noteInteractionOwnerLocked(sessionID, projected.Interaction)
				v.mu.Unlock()
				return projected, sessionID, nil
			}
			v.mu.Unlock()
			continue
		}
		if attachment.Resync == resyncFull {
			// 宿主换代：本地缓存（含已翻的旧页）不可核验，整份重装（boardview Select 清段）。
			v.view.Select(sessionID)
		}
		// 最新一页进门、更早段按它裁剪：规则在视图缓存里（boardview B6/B7），与 TUI 同一份。
		v.view.ApplySnapshot(attachment.Snapshot)
		// 书签之后的持久行并入窗口（boardview B12）：晚于基线末行的接在尾部，早于
		// 基线首行的并入更早段——补读页与基线之间的行不能只接一半（C）。
		v.view.ExtendTail(attachment.CatchupRows)
		// 读面窗口异常（空洞 / 接缝失效重建）经既有 report 通道发声：判定只在
		// boardview 一处（WindowContiguous / MergeRebuilt），这里只做去重上报。
		v.reportWindowAnomalyLocked(sessionID)
		if v.bookmarks == nil {
			v.bookmarks = map[string]*sessionBookmark{}
		}
		v.bookmarks[sessionID] = &sessionBookmark{
			hostEpoch:   attachment.HostEpoch,
			watermark:   bookmarkWatermark(attachment),
			lastAttempt: time.Now(),
		}
		projected := projectDriverSnapshot(attachment.Snapshot, &v.view)
		v.noteInteractionOwnerLocked(sessionID, projected.Interaction)
		v.mu.Unlock()
		return projected, sessionID, nil
	}
	return protocol.Snapshot{}, "", errors.New("gui: 视图会话在读取快照期间反复切换，本次快照已放弃")
}

// resyncFull 是 contract 层 `ResyncAttachFull` 的本地字面量：本包不 import
// contract/hub（投影层只认 port 形状），值随协议 v23 冻结。
const resyncFull = "full"

// reportWindowAnomalyLocked 是 boardview `WindowContiguous()` / `MergeRebuilt()`
// 在生产代码里的消费者（反孤立门禁）：读面窗口出现空洞（压缩/截短/补读缺页）
// 或接缝失效已按回执重建锚点时，经既有 report 通道记一次。
//
// 低成本、不刷屏：判定只在 boardview 一处，这里只比较签名（会话 + 两个布尔位），
// 同一异常重复快照不重复上报；窗口恢复连续且没有待报重建时清空签名。
// 调用方持有 v.mu。
func (v *DriverView) reportWindowAnomalyLocked(sessionID string) {
	if v == nil || v.report == nil {
		return
	}
	contiguous := v.view.WindowContiguous()
	rebuilt := v.view.MergeRebuilt()
	if contiguous && !rebuilt {
		v.lastWindowIssue = ""
		return
	}
	signature := fmt.Sprintf("%s|rebuilt=%t|contiguous=%t", sessionID, rebuilt, contiguous)
	if signature == v.lastWindowIssue {
		return
	}
	v.lastWindowIssue = signature
	window := v.view.Window()
	var first, last uint64
	if len(window) > 0 {
		first, last = window[0].Seq, window[len(window)-1].Seq
	}
	reasons := make([]string, 0, 2)
	if !contiguous {
		reasons = append(reasons, "窗口内部有空洞")
	}
	if rebuilt {
		reasons = append(reasons, "接缝失效已按回执重建锚点（压缩/截短或越界）")
	}
	v.report(fmt.Sprintf(
		"gui: 会话 %s 读面窗口异常：%s（首行 seq=%d，末行 seq=%d，%d 行）；下一次 session.snapshot/attach 会重新对齐",
		sessionID, strings.Join(reasons, "；"), first, last, len(window)))
}

// bookmarkWatermark 取挂接回执里**已交付给窗口**的最靠后 source_seq。
//
// 规则（C，书签不得越过未交付给窗口的行）：
//   - 补读页没补完（`Catchup.HasMore=true`）时只能停在 `NextAfterSeq`：水位是
//     "基线已覆盖到"的点，补读页与基线之间可能还有没交付的持久行；直接跳到水位
//     等于再也不请求它们。
//   - 补读完（或没有补读页）时才取 `max(Watermark, NextAfterSeq)`：两者同一条
//     source_seq 坐标轴，且此时基线/补读已把到水位的行都带进窗口。
func bookmarkWatermark(attachment port.Attachment) uint64 {
	if attachment.Catchup != nil && attachment.Catchup.HasMore {
		return attachment.Catchup.NextAfterSeq
	}
	watermark := attachment.Watermark
	if attachment.Catchup != nil && attachment.Catchup.NextAfterSeq > watermark {
		watermark = attachment.Catchup.NextAfterSeq
	}
	return watermark
}

// projectDriverSnapshot 是 split 形态下**唯一**的快照投影点。
//
// 只填板上真有的事实：会话身份、可见行（含已翻出的更早页）、待批项、窗口位置。
// **不填**（留零值，前端显示偏空就是真的偏空）：运行原件（model/effort/plan/todo/
// teammate 看板/子代理树/上下文压缩记录）、能力清单、工作区映射——这些的 owner 在
// 引擎进程里，板上这一屏没有它们，编不出来。
//
// `Chat.Running` 也留 false：板上 `state` 是**宿主进程状态机**（dormant/active/idle/
// stopping），不是回合状态；"这一轮在不在跑"只认 `turn.*` 推送（D16），不猜。
func projectDriverSnapshot(snapshot port.Snapshot, view *boardview.Cache) protocol.Snapshot {
	// 窗口 = 更早页 + 最新窗口，**接缝行只留一份**由视图缓存保证（boardview B8：
	// 协议保证相邻页重叠 ≥1 行，按 Seq 去重，不靠"通常不会重"）。这里不再自己裁：
	// 投影只读窗口，裁剪规则一份（与 TUI 同一份）。
	rows := snapshot.Rows
	if view != nil {
		rows = view.Window()
	}
	projected := protocol.Snapshot{}
	if len(snapshot.View) > 0 {
		// Sessiond is the owner of session-local runtime/task/tool/tracing
		// projections. A malformed optional view must not turn the whole read
		// into a fake empty session, so keep the row projection as fallback.
		if err := json.Unmarshal(snapshot.View, &projected); err != nil {
			projected = protocol.Snapshot{}
		}
	}
	messages := projectDurableRows(rows)
	messages = mergeProjectedConversation(messages, projected.Conversation)
	window := snapshot.Window
	projected.ProtocolVersion = protocol.ProtocolVersion
	if projected.Revision == 0 {
		projected.Revision = window.NextBeforeSeq
	}
	projected.Session.ID = snapshot.SessionID
	if snapshot.Title != "" {
		projected.Session.Name = snapshot.Title
	}
	projected.Capabilities.SessionResume = true
	projected.Conversation = messages
	if projected.Interaction == nil {
		projected.Interaction = driverInteractionCard(snapshot)
	}
	// 坐标一致（A）：history_offset / total_messages / has_more_history 由同一个
	// 判据产出，绝不把行号与可见消息数混用——前端把三者当同一空间重算
	// （client-state.js normalizeHistoryWindow、protocol.js historyWindowed）。
	hasMoreRows := window.HasMore
	if view != nil {
		hasMoreRows = view.HasMore()
	}
	projected.HistoryOffset, projected.TotalMessages, projected.HasMoreHistory =
		driverWindowFacts(rows, messages, projected.TotalMessages, hasMoreRows)
	projected.ConversationWindow = window.WindowSize
	return projected
}

// driverWindowFacts 把窗口投影成**同一坐标系**的三个字段（A）。
//
// 坐标系只有两种来源，且绝不混用：
//   - 宿主视图给了可见总数（`viewTotal > 0`）：三个字段全在**可见消息空间**。
//     offset = 可见总数 − 窗口内可见消息数（`offset+visible==total` 恒成立，前端
//     的 `historyWindowed` 就是这条等价式）；total = 宿主可见总数（窗口比宿主
//     计数长时以窗口为准，offset 归零），has_more 等价于 offset>0。
//   - 视图缺席（老宿主/旧夹具）：三个字段全在**行空间**。offset = 窗口首行之前
//     还有多少行，total = offset + 窗口行数；has_more 取板子的回执事实
//     （`hasMoreRows`）——正常回执里它等价于 offset>0，夹具里两者矛盾时以板为准。
//
// 可见消息判据复用 `contract/protocol.DurableConversationCount`（唯一实现；
// viewstate 的同一函数是它的兼容转发），排除 system 引导行与工具回合行，
// 不在驱动侧再写一份（2026-12-10 下沉：前端不许 import application 包）。
func driverWindowFacts(rows []port.Row, messages []protocol.Message, viewTotal int, hasMoreRows bool) (offset, total int, hasMore bool) {
	if viewTotal > 0 {
		visible := protocol.DurableConversationCount(messages)
		total = viewTotal
		if visible > total {
			// 窗口里已有比宿主计数更多的可见行（宿主视图滞后）：以窗口为准，
			// 否则会算出一个负的 offset。
			total = visible
		}
		return total - visible, total, total > visible
	}
	if len(rows) > 0 && rows[0].Seq > 0 {
		offset = int(rows[0].Seq - 1)
	}
	total = offset + len(rows)
	return offset, total, hasMoreRows
}

// projectDurableRows 把板侧持久 `port.Row` 投影成前端消息骨架：
//   - 当行携带结构化事件事实（ToolCalls / ToolCallID / ToolName / Kind /
//     ReasoningContent，来自 `sessionContentOf` 或 `rowsOfDurableEvents`）时，
//     直接复用唯一投影 `contract/protocol.ProjectConversationEvents`（1 条盘上
//     tool_call 事件如实展开为 assistant 正文/思考 + K 条带 Arguments 的 tool 行），
//     因此即使 `session.history` 翻页或离线会话不带 `View`，工具入参也绝不丢失；
//   - 当行是旧板子/扁平夹具的纯文本 `port.Row`（无结构化字段）时，保留扁平骨架，
//     交由 `mergeProjectedConversation` 结合 `snapshot.View` 做 1-to-N 展开与回填。
func projectDurableRows(rows []port.Row) []protocol.Message {
	if len(rows) == 0 {
		return []protocol.Message{}
	}
	if !hasStructuredRowMetadata(rows) {
		messages := make([]protocol.Message, 0, len(rows))
		for _, row := range rows {
			messages = append(messages, protocol.Message{
				ID:        row.ID,
				Role:      row.Role,
				Content:   row.Content,
				EventSeq:  row.Seq,
				CreatedAt: row.At,
			})
		}
		return messages
	}
	events := make([]protocol.TranscriptEvent, 0, len(rows))
	for _, row := range rows {
		var toolCalls []protocol.TranscriptToolCall
		if len(row.ToolCalls) > 0 {
			toolCalls = make([]protocol.TranscriptToolCall, 0, len(row.ToolCalls))
			for _, call := range row.ToolCalls {
				toolCalls = append(toolCalls, protocol.TranscriptToolCall{
					ID:        call.ID,
					Name:      call.Name,
					Arguments: call.Arguments,
				})
			}
		}
		events = append(events, protocol.TranscriptEvent{
			Seq:              row.Seq,
			MessageID:        row.ID,
			Kind:             row.Kind,
			Role:             row.Role,
			Content:          row.Content,
			ReasoningContent: row.ReasoningContent,
			ToolCalls:        toolCalls,
			ToolCallID:       row.ToolCallID,
			Name:             row.ToolName,
			CreatedAt:        row.At,
		})
	}
	return protocol.ProjectConversationEvents(events, protocol.ConversationProjectionPolicy{})
}

func hasStructuredRowMetadata(rows []port.Row) bool {
	for _, row := range rows {
		if len(row.ToolCalls) > 0 || row.ToolCallID != "" || row.ToolName != "" ||
			row.Kind != "" || row.ReasoningContent != "" {
			return true
		}
	}
	return false
}

// mergeProjectedConversation 用持久 Rows 搭骨架——可见窗口、顺序、最终 ID/EventSeq
// 全部以它为准；sessiond 的富 View（tool payloads、reasoning、images、edit
// metadata）只有证明"是同一语义行"时才提供元数据。板上缓存仍持有的旧分页行
// 原样保留，never 会把窗口外的 unmatched 富行追加进会话。
//
// 同一语义行的判定按有界证据从紧到松对齐：
//  1. 已展开的结构化工具行（`page.Tool != nil`）：按 `Tool.ID` 配对富行并补全
//     `Duration`/`Error`/`ResultRef` 等运行期元数据，绝不覆盖已有的 `Arguments`；
//  2. 扁平 `assistant` 持久行（旧板子/旧夹具）：若同一 `EventSeq` 在富视图中展开
//     为多条行（`assistant` 正文/思考 + K 条 `role="tool"`），按序整组展开，不再
//     把 1-to-N 压成 1-to-1 导致工具入参丢失；
//  3. 持久 ID 精确命中 / append 去后缀命中 / EventSeq 相等 / payload 逐字配对；
//  4. 实时回合尾（富行 `EventSeq=0` 且持久 `tool_call` 行缺 `message_id`）：当一条
//     `tool_result` 命中但同 `Tool.ID` 的 `role="tool"` 尚未产出时，用其配对的富
//     `role="tool"` 替换紧邻的前置空 `assistant` 占位行，若无前置占位行则把
//     `Arguments` 回填到 `tool_result.Tool` 上。
//
// 每条富行至多为一条持久行供血（consumed 对齐）：live append 后两边各自编号，
// 同一持久 id 甚至可能指向另一角色的占位行；不做消费检查时，后一条
// todo_done/write_file 的结果会偷走前一条行的卡片或被错误换血。
func mergeProjectedConversation(pageRows, richRows []protocol.Message) []protocol.Message {
	if len(richRows) == 0 {
		return pageRows
	}
	if len(pageRows) == 0 {
		return richRows
	}
	consumed := make([]bool, len(richRows))
	richByID := make(map[string]int, len(richRows))
	richBySeq := make(map[uint64][]int, len(richRows))
	richToolStartByCallID := make(map[string]int)
	richToolResultByCallID := make(map[string]int)
	for index, row := range richRows {
		if row.ID != "" {
			richByID[row.ID] = index
		}
		if row.EventSeq > 0 {
			richBySeq[row.EventSeq] = append(richBySeq[row.EventSeq], index)
		}
		if row.Tool != nil && row.Tool.ID != "" {
			if row.Role == "tool" {
				if _, exists := richToolStartByCallID[row.Tool.ID]; !exists {
					richToolStartByCallID[row.Tool.ID] = index
				}
			} else if row.Role == "tool_result" {
				if _, exists := richToolResultByCallID[row.Tool.ID]; !exists {
					richToolResultByCallID[row.Tool.ID] = index
				}
			}
		}
	}
	proof := func(row protocol.Message, index int) bool {
		return index >= 0 && index < len(richRows) &&
			!consumed[index] && compatibleProjectedRows(row, richRows[index])
	}
	match := func(row protocol.Message) (int, bool) {
		// 结构化已展开的工具行：优先按框架 tool-call ID 精确对齐，避免同 seq 多卡串台。
		if row.Tool != nil && row.Tool.ID != "" {
			if row.Role == "tool" {
				if index, ok := richToolStartByCallID[row.Tool.ID]; ok && proof(row, index) {
					return index, true
				}
			} else if row.Role == "tool_result" {
				if index, ok := richToolResultByCallID[row.Tool.ID]; ok && proof(row, index) {
					return index, true
				}
			}
		}
		// ID 精确命中：最强证据，直接采用。
		if index, ok := richByID[row.ID]; row.ID != "" && ok && proof(row, index) {
			return index, true
		}
		// append 去后缀：一个逻辑事件拆多行时，持久行为 `...-0`，富视图保留
		// 逻辑 ID。仅凭后缀不能换行，仍要角色/payload 证据兜底。
		if baseID := projectedAppendBaseID(row.ID); baseID != row.ID {
			if index, ok := richByID[baseID]; ok && proof(row, index) {
				return index, true
			}
		}
		// EventSeq 对齐：富视图带序时是最便宜的次强证据。
		if row.EventSeq > 0 {
			for _, index := range richBySeq[row.EventSeq] {
				if proof(row, index) {
					return index, true
				}
			}
		}
		return pairProjectedRowByPayload(row, richRows, consumed)
	}
	merged := make([]protocol.Message, 0, len(pageRows)+len(richRows))
	emittedToolStart := make(map[string]bool)
	unmatchedEmptyAssistants := make(map[int]bool)

	recordEmittedTool := func(msg protocol.Message) {
		if msg.Role == "tool" && msg.Tool != nil && msg.Tool.ID != "" {
			emittedToolStart[msg.Tool.ID] = true
		}
	}

	for _, row := range pageRows {
		// 1-to-N 展开：扁平 assistant 持久行对应富视图中同一 EventSeq 展开的
		// assistant(正文/思考) + K 条 role="tool"（携带 Arguments）。整组按序产出，
		// 避免单行匹配把工具入参丢掉。
		if expanded := expandFlatAssistantRowBySeq(row, richRows, richBySeq, consumed); len(expanded) > 0 {
			for _, item := range expanded {
				merged = append(merged, item)
				recordEmittedTool(item)
			}
			continue
		}
		var out protocol.Message
		matched := false
		if index, ok := match(row); ok {
			consumed[index] = true
			out = mergeMatchedProjectedRow(richRows[index], row)
			matched = true
		} else {
			// 对不上的持久行必须留在窗口里——它承担顺序/ID/内容底线；
			// 丢弃会让这一行从前端消失，绝不允许。
			out = row
		}
		if !matched && row.Role == "assistant" && strings.TrimSpace(row.Content) == "" && row.Tool == nil {
			unmatchedEmptyAssistants[len(merged)] = true
			merged = append(merged, out)
			continue
		}
		if out.Role == "tool_result" && out.Tool != nil && out.Tool.ID != "" && !emittedToolStart[out.Tool.ID] {
			if startIdx, ok := richToolStartByCallID[out.Tool.ID]; ok && !consumed[startIdx] {
				if slot, found := findPrecedingEmptyAssistantSlot(merged, unmatchedEmptyAssistants); found {
					startRow := richRows[startIdx]
					if startRow.EventSeq == 0 {
						startRow.EventSeq = merged[slot].EventSeq
					}
					merged[slot] = startRow
					delete(unmatchedEmptyAssistants, slot)
					consumed[startIdx] = true
					emittedToolStart[out.Tool.ID] = true
				} else if out.Tool.Arguments == "" && richRows[startIdx].Tool != nil && richRows[startIdx].Tool.Arguments != "" {
					toolCopy := *out.Tool
					toolCopy.Arguments = richRows[startIdx].Tool.Arguments
					out.Tool = &toolCopy
				}
			}
		}
		merged = append(merged, out)
		recordEmittedTool(out)
	}
	return merged
}

// expandFlatAssistantRowBySeq 把扁平 assistant 持久行展开为富视图中同一 EventSeq
// 对应的整组行（0..1 条 assistant + 1..K 条 role="tool"）。只有当同 seq 存在
// 至少 1 条 tool 富行且总计 ≥2 条行（或带正文的 assistant + tool）时才触发，
// 普通单行仍走标准 1-to-1 路径。
func expandFlatAssistantRowBySeq(
	page protocol.Message,
	richRows []protocol.Message,
	richBySeq map[uint64][]int,
	consumed []bool,
) []protocol.Message {
	if page.Role != "assistant" || page.Tool != nil || page.EventSeq == 0 {
		return nil
	}
	seqIndices := richBySeq[page.EventSeq]
	if len(seqIndices) < 2 {
		return nil
	}
	group := make([]int, 0, len(seqIndices))
	toolCount := 0
	assistantMatchesPage := strings.TrimSpace(page.Content) == ""
	for _, idx := range seqIndices {
		if consumed[idx] {
			continue
		}
		rich := richRows[idx]
		if rich.Role == "tool" && rich.Tool != nil {
			group = append(group, idx)
			toolCount++
			continue
		}
		if rich.Role == "assistant" {
			group = append(group, idx)
			if strings.TrimSpace(rich.Content) == strings.TrimSpace(page.Content) ||
				(page.ID != "" && rich.ID == page.ID) {
				assistantMatchesPage = true
			}
		}
	}
	if toolCount == 0 || len(group) < 2 || !assistantMatchesPage {
		return nil
	}
	expanded := make([]protocol.Message, 0, len(group))
	for _, idx := range group {
		consumed[idx] = true
		item := richRows[idx]
		item.EventSeq = page.EventSeq
		expanded = append(expanded, item)
	}
	return expanded
}

// findPrecedingEmptyAssistantSlot 向前回溯紧邻的一段 tool_result/已恢复 tool 之前，
// 查找是否存在因 live EventSeq=0 + 空 message_id 而未匹配的空 assistant 占位行。
func findPrecedingEmptyAssistantSlot(merged []protocol.Message, unmatchedEmpty map[int]bool) (int, bool) {
	if len(unmatchedEmpty) == 0 {
		return 0, false
	}
	for index := len(merged) - 1; index >= 0; index-- {
		if unmatchedEmpty[index] {
			return index, true
		}
		if merged[index].Role == "tool" || merged[index].Role == "tool_result" {
			continue
		}
		break
	}
	return 0, false
}

func mergeMatchedProjectedRow(rich, page protocol.Message) protocol.Message {
	out := withProjectedIdentity(rich, page)
	// 富视图的空占位行不得覆盖已落盘的非空正文/思考（同进程刷新时若 ID 对上空占位，
	// 会把最终 assistant 回复抹成空串并被前端与轨迹页过滤掉）。
	if strings.TrimSpace(out.Content) == "" && strings.TrimSpace(page.Content) != "" {
		out.Content = page.Content
	}
	if strings.TrimSpace(out.ReasoningContent) == "" && strings.TrimSpace(page.ReasoningContent) != "" {
		out.ReasoningContent = page.ReasoningContent
	}
	if page.Tool != nil && page.Tool.Arguments != "" && (out.Tool == nil || out.Tool.Arguments == "") {
		if out.Tool == nil {
			toolCopy := *page.Tool
			out.Tool = &toolCopy
		} else {
			toolCopy := *out.Tool
			toolCopy.Arguments = page.Tool.Arguments
			out.Tool = &toolCopy
		}
	}
	return out
}

// pairProjectedRowByPayload 是有界对齐的最后防线：live append 后富视图与持久
// rows 各自编号，ID/EventSeq 都可能对不上；此时只在两种可证明的情形下配对——
//   - tool-like 行：双方角色都在 tool/tool_result 家族、结果 payload 逐字相同。
//     空内容不算证据，否则空的 tool-call 行会互相冒认。
//   - assistant 行：正文逐字相同。流式占位行（空正文）不参与。
//
// 富行被前面的持久行消费后不可复用，防止同 payload 的多轮结果串行。
// 用户/系统等其余角色不在此猜——宁可留 lossy 行，不可张冠李戴。
func pairProjectedRowByPayload(row protocol.Message, richRows []protocol.Message, consumed []bool) (int, bool) {
	content := strings.TrimSpace(row.Content)
	if content == "" {
		return 0, false
	}
	if projectedToolLikeRole(row.Role) {
		for index, rich := range richRows {
			if consumed[index] || !projectedToolLikeRole(rich.Role) {
				continue
			}
			if strings.TrimSpace(rich.Content) == content {
				return index, true
			}
		}
		return 0, false
	}
	if row.Role == "assistant" {
		for index, rich := range richRows {
			if consumed[index] || rich.Role != "assistant" {
				continue
			}
			if strings.TrimSpace(rich.Content) == content {
				return index, true
			}
		}
	}
	return 0, false
}

// projectedAppendBaseID removes the durable append suffix used when one
// logical assistant event yields multiple transcript rows. The sessiond view
// keeps the unsuffixed logical ID, while the paged store row may be `...-0`.
// Only callers that also prove role/tool compatibility may cross that identity
// boundary; the suffix alone is never enough to replace a row.
func projectedAppendBaseID(id string) string {
	index := strings.LastIndexByte(id, '-')
	if index <= 0 || index == len(id)-1 {
		return id
	}
	for _, char := range id[index+1:] {
		if char < '0' || char > '9' {
			return id
		}
	}
	return id[:index]
}

// projectedToolLikeRole 判定 tool/tool_result 这对同族身份角色；"能不能同时算
// tool 侧"只有一个判据，写在这一处。
func projectedToolLikeRole(role string) bool {
	return role == "tool" || role == "tool_result"
}

// compatibleProjectedRows 判定富行与持久行是否可证明为同一语义行。角色相等
// 即兼容；持久 tool-call 行以 assistant 空正文落库、富视图渲染为 tool 卡的特
// 例也视为同一行；其余跨 tool/tool_result 的情形必须结果 payload 逐字一致——
// live append 后两侧独立编号，仅凭角色家族兼容会把下一条结果的错误换到自己头上。
func compatibleProjectedRows(page, rich protocol.Message) bool {
	if page.Role == rich.Role {
		return true
	}
	// A persisted tool-call row has provider role assistant and empty content;
	// the sessiond view exposes the same row as role tool with the tool payload.
	// Treating it as a role mismatch drops the card and leaves its result as raw
	// text in the conversation.
	if page.Role == "assistant" && strings.TrimSpace(page.Content) == "" &&
		rich.Role == "tool" && rich.Tool != nil {
		return true
	}
	if compatibleProjectedRole(page.Role, rich.Role) {
		return strings.TrimSpace(page.Content) != "" &&
			strings.TrimSpace(page.Content) == strings.TrimSpace(rich.Content)
	}
	return false
}

func compatibleProjectedRole(pageRole, richRole string) bool {
	if pageRole == richRole {
		return true
	}
	return projectedToolLikeRole(pageRole) && projectedToolLikeRole(richRole)
}

func withProjectedIdentity(rich, page protocol.Message) protocol.Message {
	if page.ID != "" {
		rich.ID = page.ID
	}
	if page.EventSeq > 0 {
		rich.EventSeq = page.EventSeq
	}
	return rich
}

// driverInteractionCard 把端口投影的待批项折成快照里的那张卡。
//
// 只搬字段：`Kind`/`Title`/`OpenedAt` 板上这一格没有（`session.snapshot` 的
// Interaction 只有 id/question/options/risk/tool_name/preview/timeout/proposal/
// execution），留零值——前端按"投影缺失"处置，不在这里编一个 kind。
//
// Proposal / Execution **必须原样搬过来**（2026-12 现场：GUI 卡片红字"本卡没有提案"）：
// 板子的 `InteractionView` 自 v4 起就带提案，是这条投影此前没搬，前端于是落到
// `approvalCardMissingHtml` 的降级渲染——人只能凭语气点头，正是 §3.1 I2 要挡的东西。
// 反序列化失败同样**不补一份空提案**（空十字段 = 假证据）：让 `proposal` 缺席，
// 读面如实显示"本卡没有提案"。
func driverInteractionCard(snapshot port.Snapshot) *protocol.Interaction {
	interaction := snapshot.Interaction
	if interaction == nil {
		return nil
	}
	options := make([]protocol.InteractionOption, 0, len(interaction.Options))
	for _, option := range interaction.Options {
		options = append(options, protocol.InteractionOption{ID: option.ID, Label: option.Label})
	}
	card := &protocol.Interaction{
		ID:        interaction.ID,
		SessionID: snapshot.SessionID,
		Question:  interaction.Question,
		Risk:      interaction.Risk,
		ToolName:  interaction.ToolName,
		Preview:   interaction.Preview,
		Options:   options,
		Timeout:   interaction.Timeout,
	}
	if len(interaction.Proposal) > 0 {
		var proposal protocol.Proposal
		if err := json.Unmarshal(interaction.Proposal, &proposal); err == nil {
			card.Proposal = &proposal
		}
	}
	if len(interaction.Execution) > 0 {
		var execution dto.ExecutionSummary
		if err := json.Unmarshal(interaction.Execution, &execution); err == nil {
			card.Execution = &execution
		}
	}
	return card
}

// ── History：`session.history` ↔ 驱动侧窗口 ─────────────────────────────────

type driverHistory struct{ view *DriverView }

var _ History = (*driverHistory)(nil)

// LoadMoreHistory 向前翻一页（`beforeSeq` = 当前窗口首行 seq，含接缝行）。
func (a *driverHistory) LoadMoreHistory(ctx context.Context, limit int) error {
	if a.view == nil || a.view.reads == nil {
		return errors.New("gui: split 形态下没有 session.history 读面（端口缺失）")
	}
	view := a.view
	view.mu.Lock()
	defer view.mu.Unlock()
	sessionID := view.view.SessionID()
	if sessionID == "" {
		return errors.New("gui: 驱动侧还没有视图会话，没有可翻的历史")
	}
	// 接缝 = **整个窗口**的首行（含最新页）。不能用 `OlderFirstSeq()`：没翻过更早段
	// 时它是 0，而协议里 before=0 表示"读最新一页"——那会把刚才那一页原样再读一次，
	// MergePage 按接缝把所有行丢掉，added=0，表现为"点了加载更早却永远不动"。
	// 这是 TUI 与 GUI 的**同一条**规则（boardview B10：翻页坐标用 WindowFirstSeq）。
	page, err := view.reads.History(ctx, sessionID, view.view.WindowFirstSeq(), limit)
	if err != nil {
		return err
	}
	// 接缝行去重、升序、翻页回执的 has_more 记账都在视图缓存里（boardview B8）。
	view.view.MergePage(page)
	return nil
}

// LoadLatestHistory 回到最新一页（丢掉已翻出来的旧页）。
func (a *driverHistory) LoadLatestHistory(ctx context.Context) error {
	if a.view == nil || a.view.reads == nil {
		return errors.New("gui: split 形态下没有 session.snapshot 读面（端口缺失）")
	}
	view := a.view
	view.mu.Lock()
	defer view.mu.Unlock()
	sessionID := view.view.SessionID()
	if sessionID == "" {
		return errors.New("gui: 驱动侧还没有视图会话，没有可回的历史")
	}
	view.view.ClearOlder()
	// 读一次板上最新窗口：读不出来要让调用方看见（"回到最新"没做成不能当成功），
	// 读出来的内容由随后的 Snapshot 投影（这一格只回 error，不搬数据）。
	if _, err := view.reads.Snapshot(ctx, sessionID, 0); err != nil {
		return err
	}
	return nil
}

// ── SessionCatalog：`session.list` / `session.snapshot` / `session.input_index` 三格接上，两格明说没有 ──

type driverSessionCatalog struct {
	view    *DriverView
	catalog port.Catalog
}

var _ SessionCatalog = (*driverSessionCatalog)(nil)

// ListSessions 折 `session.list`（板侧索引 → 目录行）。
//
// 这一格**没有 error 通道**（端口形状是 D21 判定的"纯内存读"），split 形态下它却
// 会失败（板不可达）。失败时不能假装"没有会话"：返回空目录 + 经 Report 上报一行
// 原因（装配处把它接到 stderr）。
//
// 状态事实四格（Status/ApprovalCount/Unread/FailureKind）逐字搬运板侧读时投影：
// hub 是唯一 owner（F4），驱动不重算、不翻译宿主进程状态机（`summary.State` 是
// `active/idle/...`，不是可见状态），也不把"板子没给"补成 idle/false。缺字段 =
// 前半句没有事实，前端按灰点处置。
// 仍然留零的只有 TokenCount/Resident：板上这一格没有对应事实（不是遗漏）。
func (a *driverSessionCatalog) ListSessions(ctx context.Context) []protocol.SessionInfo {
	if a.catalog == nil {
		a.report("session.list 不可用：split 形态下没有 Catalog 端口")
		return nil
	}
	summaries, err := a.catalog.ListSessions(ctx)
	if err != nil {
		a.report(fmt.Sprintf("session.list 失败（目录按空处理，不代表板上没有会话）：%v", err))
		return nil
	}
	return projectSessionSummaries(summaries)
}

// projectSessionSummaries 是 session.list 摘要到前端目录行的唯一投影点
// （ListSessions 与 ViewSnapshot 的缓存读共用，不维护第二份字段映射）。
func projectSessionSummaries(summaries []port.SessionSummary) []protocol.SessionInfo {
	sessions := make([]protocol.SessionInfo, 0, len(summaries))
	for _, summary := range summaries {
		sessions = append(sessions, protocol.SessionInfo{
			ID:            summary.SessionID,
			Name:          summary.Title,
			UpdatedAt:     summary.UpdatedAt,
			Status:        summary.Status,
			ApprovalCount: summary.ApprovalCount,
			Unread:        summary.Unread,
			FailureKind:   summary.FailureKind,
			IsSubsession:  summary.IsSubsession,
		})
	}
	return sessions
}

func (a *driverSessionCatalog) report(message string) {
	if a.view != nil && a.view.report != nil {
		a.view.report(message)
	}
}

// SnapshotOf 读**指定**会话的一屏（`session.snapshot`），折成会话粒度制品。
func (a *driverSessionCatalog) SnapshotOf(ctx context.Context, sessionID string) (protocol.SessionSnapshot, error) {
	if a.view == nil || a.view.reads == nil {
		return protocol.SessionSnapshot{}, errors.New("gui: split 形态下没有 session.snapshot 读面（端口缺失）")
	}
	snapshot, err := a.view.reads.Snapshot(ctx, sessionID, 0)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	full := projectDriverSnapshot(snapshot, nil)
	return protocol.SessionSnapshot{
		ProtocolVersion:    protocol.ProtocolVersion,
		Revision:           full.Revision,
		Session:            full.Session,
		Conversation:       full.Conversation,
		HasMoreHistory:     full.HasMoreHistory,
		ConversationWindow: full.ConversationWindow,
		TotalMessages:      full.TotalMessages,
	}, nil
}

// GetSessionTranscript 是**未接**的一格：板上没有按 (fromSeq,toSeq) 区间读的办法
// （`session.history` 是按 beforeSeq 翻页），照抄成"从 history 拼"会给出错位的
// 轨迹行——错位的轨迹比没有轨迹更糟。
func (a *driverSessionCatalog) GetSessionTranscript(context.Context, string, uint64, uint64) ([]protocol.TranscriptEvent, error) {
	return nil, &UnwiredError{
		Grid:   "会话轨迹（GetSessionTranscript）｜port.SessionCatalog",
		Reason: "缺板上按 (fromSeq,toSeq) 区间读的方法：session.history 只按 beforeSeq 翻页，拼出来的轨迹会错位（不拿它顶替）",
	}
}

// SessionInputIndex 读整会话的全量用户输入索引（split：板侧 session.input_index）。
//
// catalog 由 hubclient 提供；旧宿主/测试替身没有这个方法时显式 UnwiredError，
// 不回空索引——空索引会被前端画成"这个会话没有用户输入"。
func (a *driverSessionCatalog) SessionInputIndex(ctx context.Context, sessionID string) (protocol.SessionInputIndex, error) {
	reader, ok := a.catalog.(port.SessionInputIndexReader)
	if !ok || reader == nil {
		return protocol.SessionInputIndex{}, &UnwiredError{
			Grid:   "输入索引（SessionInputIndex）｜port.SessionCatalog",
			Reason: "板上没有 session.input_index 方法（旧宿主需升级；不会用空索引冒充）",
		}
	}
	return reader.SessionInputIndex(ctx, sessionID)
}

// WaitCatalogRefresh 是**未接**的一格：它等的是**本进程目录收敛**，跨进程之后没有
// 对应语义（板侧 `session.list` 就是权威索引，没有"再等一轮刷新"这回事）。
func (a *driverSessionCatalog) WaitCatalogRefresh(context.Context) error {
	return &UnwiredError{
		Grid:   "目录收敛等待（WaitCatalogRefresh）｜port.SessionCatalog",
		Reason: "缺本进程目录：split 形态下 session.list 直读板侧索引，没有\"再等一轮刷新\"这个语义",
	}
}

// ── 提交：`turn.on` ─────────────────────────────────────────────────────────

type driverSessionSubmit struct {
	view         *DriverView
	turns        port.Turns
	conversation port.ConversationSessions
	raw          SessionSubmitter
}

var _ SessionSubmitter = (*driverSessionSubmit)(nil)

// SessionAttachmentSubmitter 声明在 `gui/bridge_session.go`（桥面只在 owner 真的
// 实现它时才交出文档附件）。split 形态下 owner 是本类型：编译期钉住"桥面能补上
// 文档"这件事，不允许退回"文档附件提交面未装配"。
var _ SessionAttachmentSubmitter = (*driverSessionSubmit)(nil)

func (a *driverSessionSubmit) SubmitToSession(ctx context.Context, sessionID, text string) error {
	return a.SubmitToSessionWithImages(ctx, sessionID, text, nil)
}

// SubmitToSessionWithImages goes through conversation.chat for text when that
// owner is wired. conversation.chat reaches Application Submission, which owns
// draft materialization, title derivation and the in-flight queue.
//
// Images take the SessionSubmitter path instead: conversation.chat only carries
// text, while SessionSubmitter maps the already-uploaded media refs onto
// turn.on.attachments. Every image must have been attached through media.attach
// first, so the host can resolve the refs into this user row and the model sees
// the same bytes. Dropping images and reporting success is never an option.
//
// 文档附件不走这里：它们是 ref 列表，随 conversation.chat 的 document_refs 上板，
// 见 SubmitToSessionWithAttachmentsReceipt（与图片是两个通道，不合并）。
func (a *driverSessionSubmit) SubmitToSessionWithImages(ctx context.Context, sessionID, text string, images []dto.ComposerImage) error {
	_, err := a.SubmitToSessionWithImagesReceipt(ctx, sessionID, text, images, "")
	return err
}

// SubmitToSessionWithImagesReceipt is the single GUI submit implementation for
// both old and receipt-preserving call sites.
func (a *driverSessionSubmit) SubmitToSessionWithImagesReceipt(
	ctx context.Context,
	sessionID, text string,
	images []dto.ComposerImage,
	clientMsgID string,
) (dto.ChatReceipt, error) {
	if sessionID == "" {
		sessionID = a.view.SessionID()
	}
	if sessionID == "" {
		return dto.ChatReceipt{}, errors.New("gui: 驱动侧还没有视图会话，不知道该把这句话发给谁")
	}
	if len(images) > 0 {
		if a.raw == nil {
			return dto.ChatReceipt{}, &UnwiredError{
				Grid:   "带图提交（SubmitToSessionWithImages）｜port.SessionSubmitter",
				Reason: "缺 port.SessionSubmitter 的 owner：没有能把 media refs 带到 turn.on.attachments 的提交面",
			}
		}
		if receiptSubmitter, ok := a.raw.(SessionReceiptSubmitter); ok {
			receipt, err := receiptSubmitter.SubmitToSessionWithImagesReceipt(
				ctx, sessionID, text, images, clientMsgID,
			)
			if err == nil {
				a.view.noteSessionSubmitted(ctx, sessionID)
			}
			return receipt, err
		}
		if err := a.raw.SubmitToSessionWithImages(ctx, sessionID, text, images); err != nil {
			return dto.ChatReceipt{}, err
		}
		a.view.noteSessionSubmitted(ctx, sessionID)
		return dto.ChatReceipt{
			Accepted: true, SessionID: sessionID, ClientMsgID: clientMsgID,
			State: dto.RecoveryLive,
		}, nil
	}
	if a.conversation != nil {
		receipt, err := a.conversation.Chat(ctx,
			dto.ConversationSessionRef{Kind: dto.ConversationMain, SessionID: sessionID},
			dto.ConversationChatRequest{Message: text, ClientMsgID: clientMsgID},
		)
		if err != nil {
			return dto.ChatReceipt{}, fmt.Errorf("gui: conversation.chat 提交失败: %w", err)
		}
		if !receipt.Accepted {
			return dto.ChatReceipt{}, errors.New("gui: conversation.chat 未被受理")
		}
		a.view.noteSessionSubmitted(ctx, sessionID)
		return receipt, nil
	}
	if a.turns == nil {
		return dto.ChatReceipt{}, errors.New("gui: split 形态下没有 conversation.chat / turn.on 提交面（端口缺失）")
	}
	if err := a.startTurn(ctx, sessionID, text, clientMsgID); err != nil {
		return dto.ChatReceipt{}, err
	}
	a.view.noteSessionSubmitted(ctx, sessionID)
	return dto.ChatReceipt{
		Accepted: true, SessionID: sessionID, ClientMsgID: clientMsgID,
		State: dto.RecoveryLive,
	}, nil
}

// SubmitToSessionWithAttachments 是带附件提交的无回执拼写（bridge_session.go 的
// SubmitToSessionWithAttachments 经 owner 断言落到这里）。
func (a *driverSessionSubmit) SubmitToSessionWithAttachments(
	ctx context.Context,
	sessionID, text string,
	images []dto.ComposerImage,
	documents []dto.ComposerDocument,
) error {
	_, err := a.SubmitToSessionWithAttachmentsReceipt(ctx, sessionID, text, images, documents, "")
	return err
}

// SubmitToSessionWithAttachmentsReceipt 是 split GUI 的带文档提交口，满足
// gui.SessionAttachmentSubmitter。
//
// 文档只以 **ref 列表**上进 conversation.chat（dto.ConversationChatRequest.DocumentRefs）：
// 字节留在目标会话的媒体分区，由目标宿主的会话提交面（同一份
// application/session.SubmitApplication 准入实现）重新解析成展示元数据并落进这条
// 用户消息。解析失败在宿主侧整条拒绝——与 mono 桥面同口径，宁可让用户重选，也不写
// 一条指着打不开的文档的消息。
//
// 图片仍走既有 turn.on 通道（conversation.chat 只承载正文）。两个通道没有合并形态，
// 因此"图片 + 文档同一条提交"在这里显式拒绝：静默丢一半附件比拒绝更糟。
// 没有文档时逐字委托 SubmitToSessionWithImagesReceipt——旧纯文本/仅图片路径的
// wire 形状与行为一个字节都不变。
func (a *driverSessionSubmit) SubmitToSessionWithAttachmentsReceipt(
	ctx context.Context,
	sessionID, text string,
	images []dto.ComposerImage,
	documents []dto.ComposerDocument,
	clientMsgID string,
) (dto.ChatReceipt, error) {
	if len(documents) == 0 {
		return a.SubmitToSessionWithImagesReceipt(ctx, sessionID, text, images, clientMsgID)
	}
	if sessionID == "" {
		sessionID = a.view.SessionID()
	}
	if sessionID == "" {
		return dto.ChatReceipt{}, errors.New("gui: 驱动侧还没有视图会话，不知道该把这句话发给谁")
	}
	// 图片字节不需要在这里二次携带：AttachComposerImage 已把它们挂进目标会话的
	// imageattach 待随图队列，conversation.chat 起回合时由同一个 wrapper 取走。
	// 但展示元数据必须随消息行落盘：图片 ref 也随 conversation.chat 上板，由目标
	// 宿主解析成用户行 images（与 document_refs 同一条附件解析纪律）。
	if a.conversation == nil {
		return dto.ChatReceipt{}, &UnwiredError{
			Grid:   "带文档提交（SubmitToSessionWithAttachments）｜port.ConversationSessions",
			Reason: "conversation.chat 未装配：没有能把附件 ref 带到会话提交面的通道",
		}
	}
	refs := make([]string, 0, len(documents))
	for _, document := range documents {
		if ref := strings.TrimSpace(document.Ref); ref != "" {
			refs = append(refs, ref)
		}
	}
	if len(refs) == 0 {
		return dto.ChatReceipt{}, errors.New("gui: 文档附件缺少 ref，不能提交")
	}
	imageRefs := make([]string, 0, len(images))
	for _, image := range images {
		if ref := strings.TrimSpace(image.Ref); ref != "" {
			imageRefs = append(imageRefs, ref)
		}
	}
	receipt, err := a.conversation.Chat(ctx,
		dto.ConversationSessionRef{Kind: dto.ConversationMain, SessionID: sessionID},
		dto.ConversationChatRequest{
			Message: text, ClientMsgID: clientMsgID, DocumentRefs: refs, ImageRefs: imageRefs,
		},
	)
	if err != nil {
		return dto.ChatReceipt{}, fmt.Errorf("gui: conversation.chat 提交失败: %w", err)
	}
	if !receipt.Accepted {
		return dto.ChatReceipt{}, errors.New("gui: conversation.chat 未被受理")
	}
	a.view.noteSessionSubmitted(ctx, sessionID)
	return receipt, nil
}

// startTurn 走后端 turn.on 路由。普通对话优先走 conversation.chat（由 Application
// 统一物化草稿/派生标题/排队）；sigil 命令则必须走这里，让 sessiond 的输入路由器
// 识别 / # $，而不是把命令正文送进模型。
//
// clientMsgID 是前端（或提交面）生成的提交身份（WP-1）：这里只透传进 turn.on 的
// client_msg_id，不改写；没有调用方身份的遗留提交（sigil 桥）才回退驱动本地键并
// 打点——绝不静默重造，也不回静态值（同文第二次提交会被板上幂等表当重放烧掉）。
func (a *driverSessionSubmit) startTurn(ctx context.Context, sessionID, text, clientMsgID string) error {
	if a.turns == nil {
		return errors.New("gui: split 形态下没有 turn.on 提交面（端口缺失）")
	}
	id := strings.TrimSpace(clientMsgID)
	if id == "" {
		id = a.view.nextClientMsgID("turn")
		if a.view.report != nil {
			a.view.report("turn.on 提交没有前端身份，回退驱动本地幂等键 " + id)
		}
	}
	receipt, err := a.turns.StartTurn(ctx, port.TurnRequest{
		SessionID:   sessionID,
		ClientMsgID: id,
		Text:        text,
	})
	if err != nil {
		return err
	}
	if !receipt.Accepted {
		return errors.New("gui: turn.on 未被受理（板子拒收，未给出原因）")
	}
	return nil
}

type driverSubmission struct {
	view         *DriverView
	turns        port.Turns
	conversation port.ConversationSessions
}

var _ Submitter = (*driverSubmission)(nil)

// Submit 向**当前视图会话**提交（视图会话是驱动本地状态，见 driver_deps.go 文件头）。
func (a *driverSubmission) Submit(ctx context.Context, text string) error {
	sessionID := a.view.SessionID()
	if sessionID == "" {
		return errors.New("gui: 驱动侧还没有视图会话（先 Select 一个会话再发）")
	}
	submit := &driverSessionSubmit{view: a.view, turns: a.turns, conversation: a.conversation}
	return submit.SubmitToSession(ctx, sessionID, text)
}

// ── Turn：只接 `turn.off`，其余四格是**本进程**语义（split 下如实为"没有"）────

type driverTurn struct {
	view   *DriverView
	turns  port.Turns
	report func(string)
}

var _ TurnControl = (*driverTurn)(nil)

// BeginGracefulShutdown 是**纯本地状态位**（mono 形态置 draining）：split 形态下本
// 进程没有会话单元可排空，收工走 `Residency`（board.shutdown）。这里不假装置位。
func (a *driverTurn) BeginGracefulShutdown(context.Context) { a.note("BeginGracefulShutdown") }

// AnyChatRunning 读的是**本进程**的会话单元状态：split 形态下本进程没有会话单元，
// 所以恒为 false 是**真话**（在跑的回合在宿主进程里，板上才知道）。
//
// 底线：GUI 的关窗判据不该用它——要问"板上有没有在跑"得读 `session_state` 推送。
func (a *driverTurn) AnyChatRunning(context.Context) bool { return false }

// CancelAllChats 遍历本进程登记的 cancel 闭包：split 形态下没有这种闭包。
func (a *driverTurn) CancelAllChats(context.Context) { a.note("CancelAllChats") }

// CancelChat 是 `turn.off`：停掉当前视图会话的运行中回合。
func (a *driverTurn) CancelChat(ctx context.Context, requestID string) (bool, error) {
	if a.turns == nil {
		return false, errors.New("gui: split 形态下没有 turn.off 命令面（端口缺失）")
	}
	sessionID := a.view.SessionID()
	if sessionID == "" {
		return false, errors.New("gui: 驱动侧还没有视图会话，没有可停的回合")
	}
	receipt, err := a.turns.StopTurn(ctx, port.StopRequest{
		SessionID:   sessionID,
		ClientMsgID: a.view.nextClientMsgID("stop"),
		TurnID:      requestID,
	})
	if err != nil {
		return false, err
	}
	// Accepted 只表示受理（D16）：真实是否停下看 `turn.interrupted` 推送。
	return receipt.Accepted, nil
}

// WaitForIdle 等本进程的回合空闲：split 形态下没有本进程回合，立刻返回。
func (a *driverTurn) WaitForIdle(context.Context) error { return nil }

func (a *driverTurn) note(method string) {
	if a.report == nil {
		return
	}
	a.report(fmt.Sprintf("turn.%s 在 split 形态下没有本进程语义（回合在宿主进程里），调用被忽略", method))
}

// ── Interaction：`interaction.answer` ───────────────────────────────────────

type driverInteraction struct {
	view    *DriverView
	answers port.Answers
}

var _ InteractionResolver = (*driverInteraction)(nil)

func (a *driverInteraction) Resolve(ctx context.Context, interactionID, optionID string) error {
	if a.answers == nil {
		return errors.New("gui: split 形态下没有 interaction.answer 命令面（端口缺失）")
	}
	// 归属优先：裁决按**这张卡自己的会话**送（`interactionOwners`，来自板侧快照回执）。
	// 不知道归属才回退当前视图会话——用视图会话兜底只对"卡片就在当前视图上"成立，
	// 一旦人在别的会话上点这张卡，那条兜底会把裁决送错会话、卡永远结不掉。
	sessionID := a.view.interactionOwner(interactionID)
	if sessionID == "" {
		sessionID = a.view.SessionID()
	}
	if sessionID == "" {
		return errors.New("gui: 驱动侧还没有视图会话，也不知道这张待批卡属于哪个会话")
	}
	receipt, err := a.answers.AnswerInteraction(ctx, port.AnswerRequest{
		SessionID:     sessionID,
		InteractionID: interactionID,
		OptionID:      optionID,
		ClientMsgID:   a.view.nextClientMsgID("answer"),
	})
	if err != nil {
		return err
	}
	if !receipt.Accepted {
		return errors.New("gui: interaction.answer 未被受理（板子拒收，未给出原因）")
	}
	return nil
}

// ── Resume / Meta：`session.resume` 与**只有** pin/unpin ─────────────────────

type driverResume struct {
	view      *DriverView
	lifecycle port.SessionLifecycle
}

var _ SessionResumer = (*driverResume)(nil)

// Resume 是 `session.resume`：板子唤醒该会话（分配 epoch），**并把驱动侧视图切过去**。
//
// 切视图不是可选项：不切的话"唤醒成功"之后界面还停在旧会话上——那正是
// "看起来做成了、其实没做成"。
func (a *driverResume) Resume(ctx context.Context, sessionID string) error {
	if a.lifecycle == nil {
		return errors.New("gui: split 形态下没有 session.resume 命令面（端口缺失）")
	}
	if _, err := a.lifecycle.ResumeSession(ctx, sessionID); err != nil {
		return err
	}
	a.view.Select(sessionID)
	// 显式恢复已经唤醒宿主：即使原先是空草稿，也恢复附加读面读取并收起其它
	// 纯空草稿宿主。
	a.view.clearEmptyDraft(sessionID)
	a.view.retireOtherEmptyDrafts(ctx, a.lifecycle, sessionID)
	return nil
}

// draftBeginFlight 是一次进行中的 Begin。并发调用方（ensureViewSession 的快照
// 轮询、新建会话按钮）等在 done 上共享同一份结果，而不是各自再铸一个 sid。
type draftBeginFlight struct {
	done chan struct{}
	err  error
}

// driverDraft 是草稿入口的唯一实现（ViewSnapshot 的启动兜底与 Dependencies.Draft
// 共用）。QA 2026-11-13 发现 4（一发两会话）的根因在这里：Begin 的
// create+Select 窗口内任何并发快照轮询都会再走一次 Begin。自 1f3a5e32 的 lazy
// spawn 起 Begin 不再 session.resume（宿主由首条消息的 turn.on 唤醒），窗口
// 变短但并发仍然存在，两条约束钉住身份不变：
//
//  1. 单飞：同时只允许一个 Begin 在跑，并发调用方等在同一个 flight 上共享结果；
//  2. 草稿槽：铸造发生在**意图落地之前**——slotSession 是已铸造但尚未成功进入
//     视图的 sid，失败重试复用它（create 已成功则只补 resume），成功进入视图即
//     消费。判据与 sessiond 侧同语义实现对齐（kernel/sessionpolicy/draft.go 的
//     草稿槽：一份进入新草稿的意图 = 一个早分配 SID；application/session/
//     draft_entry.go 的 `state.Draft → nil`），驱动侧只覆盖"意图尚未落地"的窗口，
//     不复判宿主物化状态——成功之后的幂等判定由前端的 session.draft 门负责，
//     这里不造第二份。
type driverDraft struct {
	view      *DriverView
	lifecycle port.SessionLifecycle

	mu          sync.Mutex
	inFlight    *draftBeginFlight
	slotSession string
	slotCreated bool
}

var _ DraftStarter = (*driverDraft)(nil)

func (d *driverDraft) Begin(ctx context.Context) error {
	return d.begin(ctx, "", false)
}

// BeginIfEmpty 仅在视图仍为空时进入新草稿，与 Begin/BeginInWorkspace 共用同一
// 单飞门（在 d.mu 内复核 view.SessionID()，消除 ensureViewSession 检查与
// Begin 入锁之间的 TOCTOU 竞态）。
func (d *driverDraft) BeginIfEmpty(ctx context.Context) error {
	return d.begin(ctx, "", true)
}

// BeginInWorkspace 一步成型新建草稿（I3 + M3 lazy spawn）：
// 仅调用 session.create（携带 workspaceID 当场写绑定表）+ view.Select，
// 不再调用 ResumeSession（首条消息才拉起 sessiond）。
func (d *driverDraft) BeginInWorkspace(ctx context.Context, workspaceID string) error {
	return d.begin(ctx, workspaceID, false)
}

func (d *driverDraft) begin(ctx context.Context, workspaceID string, onlyIfEmpty bool) error {
	d.mu.Lock()
	if flight := d.inFlight; flight != nil {
		d.mu.Unlock()
		select {
		case <-flight.done:
			return flight.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if onlyIfEmpty && d.view != nil && d.view.SessionID() != "" {
		d.mu.Unlock()
		return nil
	}
	flight := &draftBeginFlight{done: make(chan struct{})}
	d.inFlight = flight
	slotSession, slotCreated := d.slotSession, d.slotCreated
	d.mu.Unlock()

	err := d.runBegin(ctx, &slotSession, &slotCreated, workspaceID)

	d.mu.Lock()
	d.inFlight = nil
	if err == nil {
		// 意图已落地（视图已切到该 sid）：槽消费掉，下一次显式 Begin（新建会话
		// 按钮）照旧铸新会话。
		d.slotSession, d.slotCreated = "", false
	} else {
		// 铸造之后失败：槽里留着这个 sid，下一次快照轮询的重试复用它，
		// 不遗弃 dormant 孤儿行。
		d.slotSession, d.slotCreated = slotSession, slotCreated
	}
	d.mu.Unlock()
	flight.err = err
	close(flight.done)
	return err
}

// runBegin 走 create → Select（M3 lazy spawn：不立即 resume）。
func (d *driverDraft) runBegin(ctx context.Context, slotSession *string, slotCreated *bool, workspaceID string) error {
	if d.lifecycle == nil {
		return &UnwiredError{
			Grid: "新草稿（Begin）｜port.DraftStarter", Reason: "缺 port.SessionLifecycle：板上没有 session.create 命令面",
		}
	}
	if *slotSession == "" {
		*slotSession = "s-" + randomToken()
		*slotCreated = false
	}
	if !*slotCreated {
		if _, err := d.lifecycle.CreateSession(ctx, port.CreateSessionRequest{
			SessionID:   *slotSession,
			State:       "dormant",
			WorkspaceID: strings.TrimSpace(workspaceID),
		}); err != nil {
			// create 本身失败：槽作废，下一次重试铸新 sid。
			*slotSession, *slotCreated = "", false
			return err
		}
		*slotCreated = true
	}
	d.view.Select(*slotSession)
	// 新建草稿尚未提交任何输入：保留回收资格。普通空草稿（无 workspace 绑定）
	// 额外进入 deferredReads（启动阶段跳过会唤醒宿主的附加读面）；带 workspace
	// 绑定的草稿需要在首次提交前显示项目 chip，不延迟读取。
	if strings.TrimSpace(workspaceID) == "" {
		d.view.markDeferredEmptyDraft(*slotSession)
	} else {
		d.view.markEmptyDraft(*slotSession)
	}
	// 收起除当前草稿外的其它纯空草稿宿主（Select 已对上一个视图会话做过一次；
	// 这里覆盖直接构造 DriverView 的测试替身）。
	d.view.retireOtherEmptyDrafts(ctx, d.lifecycle, *slotSession)
	return nil
}

type driverSessionMeta struct {
	lifecycle port.SessionLifecycle
}

var _ SessionMetaWriter = (*driverSessionMeta)(nil)

// SetSessionMeta 只接得上**置顶位**（`session.pin`/`session.unpin`）。
//
// 别名与排序位板上没有方法（`driver/port/session.go` 的记账）：收到非零的
// Alias/SortOrder 必须**报错**而不是"只把 pin 落下去然后回 nil"——否则用户改了别名、
// 界面说保存成功，重启后名字又变回去。
func (a *driverSessionMeta) SetSessionMeta(ctx context.Context, sessionID string, meta protocol.SessionMeta) error {
	if meta.Alias != "" || meta.SortOrder != 0 {
		return &UnwiredError{
			Grid:   "会话元数据（SetSessionMeta）｜port.SessionMetaWriter",
			Reason: "板上只有 session.pin/session.unpin（置顶位）；别名与排序位没有 session.meta 方法，只落置顶再回 nil 等于骗人",
		}
	}
	if a.lifecycle == nil {
		return errors.New("gui: split 形态下没有 session.pin/unpin 命令面（端口缺失）")
	}
	_, err := a.lifecycle.SetSessionPinned(ctx, sessionID, meta.Pinned)
	return err
}

// ── 驱动本地幂等键 ─────────────────────────────────────────────────────────

// nextClientMsgID 造一个**驱动本地**幂等键（`turn.on` / `turn.off` / `interaction.answer`
// 都靠它去重，D16）。
//
// 形状：`<driver>:<kind>:<随机>:<序号>`。随机的 8 字节让两个前端进程不会撞同一个键，
// 序号让同一进程内的重试有可读的顺序（重试用同一个键，所以键在调用点生成一次）。
func (v *DriverView) nextClientMsgID(kind string) string {
	v.mu.Lock()
	v.seq++
	seq := v.seq
	driverID := v.driverID
	v.mu.Unlock()
	if driverID == "" {
		driverID = "gui"
	}
	return fmt.Sprintf("%s:%s:%s:%d", driverID, kind, randomToken(), seq)
}

func randomToken() string {
	var buffer [8]byte
	if _, err := rand.Read(buffer[:]); err != nil {
		// 随机源不可用时退到时间戳：key 只要在本机唯一即可，不承担安全语义。
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buffer[:])
}
