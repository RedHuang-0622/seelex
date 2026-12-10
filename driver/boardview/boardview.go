// Package boardview 是**前端这一侧的板上视图缓存**：当前视图会话 + 翻页窗口 +
// 回合运行态，一份实现给两个前端（`tui.DriverClient` / `gui.DriverView`）共用。
//
// 为什么它必须存在：split 形态下引擎在别的进程，"当前视图会话"与"已翻到第几页"
// 板上都没有——它们是**前端本地状态**（plan §1 第 17/18 行：视图会话、翻页窗口
// 都不过界）。改造前两个前端把同一件事各写了一遍：TUI 在
// `tui/driver_client.go`（`tail`/`older`/`tailMore`/`olderMore`/`windowSize`）+
// `tui/driver_events.go`（`running`/`turnID`），GUI 在 `gui/driver_deps.go`
// （`DriverView.older` + `projectDriverSnapshot` + `driverHistory`）。本包把**规则**
// 收成一份，两边只留各自的投影与接线。
//
// ── 行为清单（改造前逐条从两边代码抽出；改完对着这张表对账，不是"看着差不多"）──
//
// 状态：
//
//	B1  视图会话：一份 `sessionID`。**谁去选会话**（`session.list` 挑最近活跃 /
//	    `session.resume` 成功后切过去）留在前端——那是装配与命令面，不是缓存。
//	B2  窗口两段：`tail` = 最新一页（`session.snapshot` 回的那一窗）；
//	    `older` = 往前翻到的更早行，严格早于 `tail`。
//	B3  两条 more 标志：`tailMore`（快照回执 has_more）、`olderMore`（翻页回执
//	    has_more）。`HasMore()` = 翻过页问 `olderMore`，没翻过问 `tailMore`
//	    （两侧都在回答"窗口之前还有没加载的行"，判据等价）。
//	B4  窗口口径 `windowSize`：快照/翻页回执里 `WindowSize > 0` 时覆盖；`0` 是
//	    "板还没说过"，沿用上一次（不能拿 0 把已知口径抹掉）。
//	B5  回合运行态 `running`/`turnID`：**只**由 `turn.*` 事件写（D16：起止以事件
//	    为准，`turn.on` 的回执只表示受理）；快照里的 `state` 是宿主进程状态机，
//	    不翻译成回合态。
//
// 规则：
//
//	B6  刷新只换最新一页：`ApplySnapshot` 写基线行区间 `[tailFirst, tailLast]`。
//	    窗口里已有更早段（翻过页/补读行比基线老）时，被新基线顶掉的旧 tail 行
//	    并入更早段补缝——翻过的历史不能被下一次刷新抹掉；**没有**更早段时窗口
//	    就是最新一页，被顶掉的旧行直接丢（否则每次流式刷新都堆一屏旧行，窗口
//	    随会话长度无界增长）。
//	B7  基线覆盖的行只留基线那一份：同 `Seq` 以基线行为准（编辑/压缩后序号重排
//	    会让同一行进两次）。区间内的旧行被基线替换；区间外的旧行按 `Seq` 排序保留。
//	B8  接缝行只留一份（**唯一一处去重**）：合并时页里 `Seq >= tailFirst` 的行属于
//	    "基线已有部分"→丢；其余与窗口按 `Seq` 去重；结果按 `Seq` 升序。翻页回执
//	    has_more 记进 `olderMore`，`WindowSize > 0` 时覆盖窗口口径。
//	B9  回到最新一页：`ClearOlder` 只丢基线之前（`Seq < tailFirst`）的行，
//	    `olderMore/paged` 归位；"要不要顺手读一次板"留在前端。
//	B10 翻页坐标：`WindowFirstSeq`（整个窗口首行）/ `OlderFirstSeq`（基线之前的
//	    首行，没有更早段 = 0）。
//	B11 回合态折叠：只认 `event` 推送里解得出的宿主事件；`turn.started` →
//	    `running=true` + `turn_id`；终态（`IsTerminalTurnEvent`）→ `false` + `""`；
//	    跨会话的帧不改当前视图（当前会话非空、帧自带会话非空、两者不等 → 忽略）。
//	B12 补读行并入窗口：`ExtendTail` 把书签之后的持久行按 `Seq` 归位——晚于基线
//	    末行的接在基线尾，早于基线首行的并入更早段；同 `Seq` 只留一份。交回
//	    "窗口真正新增了几行"，让前端记它自己那行日志（日志文案两边不同）。
//	B13 窗口连续性（唯一判据）：`Window()` 只交回 `mergeRows` 的产物——按 `Seq`
//	    严格升序、无重复。`WindowContiguous()` 报告窗口内部相邻 `Seq` 差是否恒为 1；
//	    基线前移/陈旧基线/补读都不会在窗口中间留洞。会话首行之前与压缩断层的
//	    边界由 `HasMore()`（还有更早的行）与 `MergeRebuilt()`（接缝失效已按回执
//	    重建锚点）显式标注，不靠"看起来连续"。
//	B14 接缝失效重建锚点：`MergePage` 收到 `SeamFound=false` 且回执没有任何
//	    "更早的行"时，请求的接缝已不存在（压缩/截短/越界）：清掉更早段，把回执
//	    页当作新基线（`MergeRebuilt()` 标记），交回安装的行数——不得静默 added=0。
//
// ── 明确**不合并**的地方（差异，不是漏项）─────────────────────────────────
//
//	D1 会话选择/切换的触发：TUI `DriverClient.enterSession`（空时 `session.list` 挑最近
//	   活跃）、GUI `DriverOptions.InitialSessionID` + `Resume` 成功后 `Select`。
//	   缓存只提供 `SessionID`/`Select`。
//	D2 has_more 进不进投影：两侧都读 `HasMore()`（没翻过问快照、翻过问翻页回执）；
//	   GUI 的 `HasMoreHistory` 因此跟进翻页回执。注意它**只是**给前端的入参：
//	   前端在 `total_messages>0` 时按 `history_offset>0` 重算，所以投影必须同时
//	   给出正确的 offset（见 `gui/driver_deps.go` 的 `projectDriverSnapshot`）。
//	D3 before_seq 口径：两侧都用 `WindowFirstSeq()`（含最新页的首行）。为 0（窗口
//	   为空）时两边动作仍不同：TUI 转 `LoadLatestHistory`，GUI 照发
//	   `session.history(before=0)`（协议：= 读最新一页）。这个差异只在空窗口出现。
//	   曾经 GUI 用 `OlderFirstSeq()`（没翻过 = 0），于是第一次"加载更早"把最新
//	   一页原样再读一次、接缝去重后 0 行新增——表现为翻页永远不动，早期消息
//	   不可达；口径现统一为 B10 的 `WindowFirstSeq()`。
//	D4 回最新要不要读板：TUI 调 `refresh` 并把结果当新一帧；GUI 只读一次把 error
//	   交出去（数据由随后 Snapshot 投影）。两边都调 `ClearOlder()`，之后各走各的。
//	D5 回合态进不进投影：TUI 投影 `Chat.Running/RequestID`；GUI 的 `Chat` 留零值
//	   （它没接事件面就如实留 false，不猜）。
//	D6 推送→事件信封：TUI → `kernel/event.Event`（`tui/driver_events.go` 的
//	   `eventOf`/`pump`），GUI → `application.Event`（`gui/view_stream.go`）。
//	   信封形状是事件端口/视图流的事，不是视图缓存；硬合并等于把两条端口的类型
//	   焊在一起，这次不动。
//	D7 幂等键格式：TUI `turn-<driver>-<n>`，GUI `<driver>:<kind>:<random>:<n>`。不动。
//	D8 投影本身不合并：两边 `protocol.Snapshot` 填的格子不同（TUI 填
//	   `Session.Status` / `Interaction.Kind+OpenedAt` / `HistoryOffset` 按可见行 /
//	   `TotalMessages` 按可见行 + has_more 补一行；GUI 填 `ProtocolVersion` /
//	   `Revision` / offset = 行数 / total = 行数 / `Interaction` 不编 Kind）。
//	   这是两个前端各自的"有损投影"口径，各有测试钉住。
//
//	D9 **合的是视图缓存，不是前端能力面**：TUI 的四格 `nil`（`Queue`/`ToolRecord`
//	   等）与 `splitUnwired*` 语义（D7 分级：关键缺拒绝启动、边缘缺降级但说原因）
//	   和 GUI 的 `DriverPortSet` 七格 + `driver_stubs.go` 的 25 格桩（逐格
//	   `*UnwiredError` 点名缺哪个端口/哪条 RPC）是两套**能力面**说法，这次一行都
//	   没动。把 TUI 的 nil 语义带到 GUI 上，等于把"降级可用"错说成"没有这个能力"。
//
// 锁：本类型**不加锁**。锁归持有它的前端（TUI 的 `DriverClient.mu`、GUI 的
// `DriverView.mu`）——两边的锁还盖着别的东西（帧日志、投影用的上一帧、幂等键
// 序号），在这里再套一层锁只会多一处锁序，省不掉调用方任何一段临界区。
// 所以下面每个方法都假设调用方已持锁。
package boardview

import (
	"encoding/json"
	"sort"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// Cache 是一块板在前端这一侧的视图缓存。零值可用（空窗口、没有视图会话）。
//
// 两个前端各持一个：TUI 放在 `DriverClient` 里，GUI 放在 `DriverView` 里。
type Cache struct {
	sessionID string

	// rows 是**已加载窗口的唯一事实**：按 Seq 升序、去重（B13，只由 mergeRows
	// 产出）。窗口 = 基线行区间 [tailFirst, tailLast] + 区间外的已知行（更早段与
	// 补读进来的更新行）；基线前移、陈旧基线、补读都不会在中间留洞。
	rows []port.Row
	// tailFirst/tailLast 是最新一页（`session.snapshot` 回的窗口）的行区间。
	// 0/0 = 还没有基线：此时整个 rows 都算"更早段"（`Older()` 交回全部）。
	tailFirst, tailLast uint64

	tailMore   bool // 最近一次基线回执的 has_more（没翻过页时 HasMore 的答案）
	olderMore  bool // 最近一次翻页回执的 has_more（翻过页时 HasMore 的答案）
	paged      bool // 是否翻过页：HasMore 问 olderMore 还是 tailMore 的判据
	windowSize int
	// rebuilt 标记最近一次 MergePage 是否按回执重建了锚点（B14）。
	rebuilt bool

	// running/turnID 是**回合**运行态（只由 `turn.*` 事件驱动，B5/B11）。
	running bool
	turnID  string
}

// Event 是 hub 推送帧投影出的前端事件形状。
//
// 它是线上事件协议在前端边界的唯一解释点：`event` 帧只解一次 HostEvent；
// `gap/local.gap` 只判一次重同步；其它传输帧不生成事件。各前端只把这个形状
// 包装成自己的事件类型，不再各自解释 Kind/Payload。
type Event struct {
	Kind        string
	Payload     json.RawMessage
	SessionID   string
	Seq         uint64
	DeliverySeq uint64
	Revision    uint64
	RequestID   string
}

// EventOfPush 把一条 `event` 推送投影成统一事件。
func EventOfPush(push port.Push) (Event, bool) {
	view, ok := push.HostEvent()
	if !ok {
		return Event{}, false
	}
	event := Event{
		Kind:        view.Kind,
		Payload:     view.Payload,
		SessionID:   push.SessionID,
		Seq:         push.Seq,
		DeliverySeq: push.Seq,
	}
	if event.Kind != contracthub.HostEventApplication {
		return event, true
	}
	var envelope contracthub.ApplicationEventPayload
	if err := json.Unmarshal(view.Payload, &envelope); err != nil || envelope.Kind == "" {
		return Event{}, false
	}
	event.Kind = envelope.Kind
	event.Payload = envelope.Payload
	event.Revision = envelope.Revision
	event.RequestID = envelope.RequestID
	return event, true
}

// IsGapPush 报告推送是否要求前端整份重同步。
func IsGapPush(push port.Push) bool {
	return push.Method == port.PushGap || push.Method == port.PushLocalGap
}

// SessionID 读当前视图会话（空 = 还没选过 / 还没读过快照）。
func (c *Cache) SessionID() string {
	if c == nil {
		return ""
	}
	return c.sessionID
}

// Select 把视图切到某个会话：换了会话，旧窗口不是这个会话的事实，整段丢掉。
//
// `windowSize` 不清：它是板子的窗口口径（`limits.history_window`），与选了哪个
// 会话无关。回合态也不清：`Select` 时手上没有更新的事实，猜一个就是在编。
func (c *Cache) Select(sessionID string) {
	if c == nil {
		return
	}
	c.sessionID = sessionID
	c.rows = nil
	c.tailFirst, c.tailLast = 0, 0
	c.tailMore, c.olderMore, c.paged, c.rebuilt = false, false, false, false
}

// ApplySnapshot 记下最新一页的基线区间，并在需要补缝时保留区间外的已知行（B6/B7）。
//
// 调用点：前端每次读回 `session.snapshot` / `session.attach` 基线之后。基线是
// 这一屏的权威：区间内的行只留基线那一份。区间外的行分两种情况：
//   - 窗口里已有更早段（`Seq < tailFirst` 的行）：保留下沉到基线以下的旧 tail 行，
//     把它们并进窗口——否则更早段与新基线之间会留下永久空洞（B13）；
//   - 没有更早段：窗口就是最新一页，被顶掉的旧行直接丢（B6 的有界性）。
//
// 晚于基线末行的已知行（`ExtendTail` 已经接进来的更新行、或被陈旧基线反超的
// 补读行）始终保留：书签可能已经越过它们，丢掉就是永久空洞。
func (c *Cache) ApplySnapshot(snapshot port.Snapshot) {
	if c == nil {
		return
	}
	first, last := firstSeq(snapshot.Rows), lastSeq(snapshot.Rows)
	// 旧基线之前是否已经有"更早段"（翻过页 / 补读行比基线老）。
	//   - 有：窗口必须从更早段连续拼到新基线，被顶掉的旧 tail 行要并进更早段补缝；
	//   - 没有：窗口就是最新一页，被顶掉的旧行直接丢——否则每次流式刷新都会把
	//     一屏旧行堆进窗口，窗口随会话长度无界增长（B6 的有界性）。
	hasEarlier := c.tailFirst > 0 && len(c.rows) > 0 && c.rows[0].Seq < c.tailFirst
	hadBaseline := c.tailFirst > 0
	kept := make([]port.Row, 0, len(c.rows))
	for _, row := range c.rows {
		if !outsideBaseline(row.Seq, first, last) {
			continue // 基线区间内的行只留基线那一份
		}
		if hadBaseline && !hasEarlier && first > 0 && row.Seq < first {
			continue // 没翻过页：窗口跟随最新一页，有界
		}
		kept = append(kept, row)
	}
	c.rows = mergeRows(kept, snapshot.Rows)
	c.tailFirst, c.tailLast = first, last
	c.tailMore = snapshot.Window.HasMore
	if snapshot.Window.WindowSize > 0 {
		c.windowSize = snapshot.Window.WindowSize
	}
}

// MergePage 把向前翻到的一页并进窗口（B8），接缝失效时按回执重建锚点（B14）。
//
// 交回真正新增到窗口的行数（帧日志用；0 = 这一页全落在窗口已有区间里）。
// 重建锚点时交回按回执安装的行数（不是新旧差集）：接缝失效不能被静默折叠成
// `added=0`，否则界面上表现为"点了加载更早却永远不动"。
func (c *Cache) MergePage(page port.HistoryPage) int {
	if c == nil {
		return 0
	}
	c.rebuilt = false
	c.paged = true
	c.olderMore = page.Window.HasMore
	if page.Window.WindowSize > 0 {
		c.windowSize = page.Window.WindowSize
	}
	if c.seamLost(page.Rows) {
		c.rebuildAnchor(page)
		return len(c.rows)
	}
	before := len(c.rows)
	c.rows = mergeRows(c.rows, rowsBelow(page.Rows, c.tailFirst))
	return len(c.rows) - before
}

// MergeRebuilt 报告最近一次 MergePage 是否因接缝失效重建了锚点（B14）。
//
// 它是"压缩/截短断层"的显式标记：窗口首行不是会话首行属于合法状态，但只有在
// `HasMore()==false` 且最近一次合并不是重建时，才是"从会话首行开始"。
func (c *Cache) MergeRebuilt() bool {
	if c == nil {
		return false
	}
	return c.rebuilt
}

// ExtendTail 把书签之后的持久行并入窗口（B12，catchup 合并的唯一入口）。
//
// 行按 Seq 归位：晚于基线末行的接在基线尾；早于基线首行的并入更早段；同 Seq
// 只留一份。补读页与基线窗口有交叠、或补读跨过基线首行时，都不能把行丢掉——
// 丢掉就是书签越过了未交付给窗口的行（C）。
//
// 交回窗口真正新增的行数。
func (c *Cache) ExtendTail(rows []port.Row) int {
	if c == nil || len(rows) == 0 {
		return 0
	}
	before := len(c.rows)
	c.rows = mergeRows(c.rows, rows)
	if c.tailFirst == 0 {
		c.tailFirst = firstSeq(rows)
	}
	if last := lastSeq(rows); last > c.tailLast {
		c.tailLast = last
	}
	return len(c.rows) - before
}

// ClearOlder 回到最新一页（B9）：丢掉基线之前的行，窗口回 `[tailFirst, tailLast]`
// 区间（补读进来的更新行仍保留）。
func (c *Cache) ClearOlder() {
	if c == nil {
		return
	}
	kept := make([]port.Row, 0, len(c.rows))
	for _, row := range c.rows {
		if c.tailFirst == 0 || row.Seq >= c.tailFirst {
			kept = append(kept, row)
		}
	}
	c.rows = mergeRows(kept)
	c.olderMore, c.paged = false, false
}

// Older 交回更早段（基线之前的行，按 Seq 升序；接缝行已去重）。
func (c *Cache) Older() []port.Row {
	if c == nil || len(c.rows) == 0 {
		return nil
	}
	if c.tailFirst == 0 {
		return c.rows
	}
	end := 0
	for end < len(c.rows) && c.rows[end].Seq < c.tailFirst {
		end++
	}
	return c.rows[:end]
}

// Tail 交回最新一页（基线区间内的行；区间外更新的补读行也在里面）。
func (c *Cache) Tail() []port.Row {
	if c == nil {
		return nil
	}
	if c.tailFirst == 0 {
		return nil
	}
	start := 0
	for start < len(c.rows) && c.rows[start].Seq < c.tailFirst {
		start++
	}
	return c.rows[start:]
}

// Window 交回完整窗口：`mergeRows` 的唯一产物，按 Seq 严格升序、无重复（B13）。
func (c *Cache) Window() []port.Row {
	if c == nil {
		return nil
	}
	return c.rows
}

// WindowContiguous 报告窗口内部是否连续：相邻行 Seq 差恒为 1（无重复、无空洞）。
//
// 它不看窗口首行是不是会话首行：那由 `HasMore()`（前面还有没加载的行）与
// `MergeRebuilt()`（接缝失效已按回执重建锚点 = 压缩/截短断层）合起来显式标注。
func (c *Cache) WindowContiguous() bool {
	if c == nil {
		return true
	}
	for index := 1; index < len(c.rows); index++ {
		if c.rows[index].Seq != c.rows[index-1].Seq+1 {
			return false
		}
	}
	return true
}

// WindowSize 是板子的窗口口径（0 = 板还没说过）。
func (c *Cache) WindowSize() int {
	if c == nil {
		return 0
	}
	return c.windowSize
}

// HasMore 报告"窗口之前还有没加载的行"（B3）：翻过页问翻页回执，没翻过问基线。
func (c *Cache) HasMore() bool {
	if c == nil {
		return false
	}
	if c.paged {
		return c.olderMore
	}
	return c.tailMore
}

// WindowFirstSeq 是整个窗口首行的 Seq（窗口空 = 0，B10）。
func (c *Cache) WindowFirstSeq() uint64 {
	if c == nil {
		return 0
	}
	return firstSeq(c.rows)
}

// OlderFirstSeq 是基线之前首行的 Seq（没有更早段 = 0，B10）。
func (c *Cache) OlderFirstSeq() uint64 {
	if c == nil {
		return 0
	}
	return firstSeq(c.Older())
}

// Running 读回合运行态（`running` 与 `request_id`，B5）。
func (c *Cache) Running() (bool, string) {
	if c == nil {
		return false, ""
	}
	return c.running, c.turnID
}

// TurnChange 是 TrackTurn 认出来的三种情况；其余帧不算回合事实。
type TurnChange int

// TrackTurn 的三种结果。
const (
	// TurnNone 不是回合事件（或不属于当前视图会话）：不该改运行态。
	TurnNone TurnChange = iota
	// TurnStarted 回合开始（`turn.started`）。
	TurnStarted
	// TurnEnded 回合结束（`turn.completed` / `interrupted` / `failed`）。
	TurnEnded
)

// TrackTurn 把 `turn.*` 推送折成回合运行态（D16），交回"发生了什么"给调用方记日志。
//
// 为什么非记不可：TUI 的 `ctrl+c` 只在运行态为真时走 `Lifecycle`，而驱动形态的
// `session.snapshot` 只回会话**进程级**状态（dormant/active/idle），没有回合级
// running（板上也不该猜）。不记这两个字段，`turn.off` 端口在界面上就永不可达。
//
// 只认本会话的帧：别的会话的回合不该改当前视图的运行态（`push.SessionID` 由板的
// 扇出器打上，空串表示板没给归属，按当前会话算）。
func (c *Cache) TrackTurn(push port.Push) (TurnChange, string, string) {
	if c == nil {
		return TurnNone, "", ""
	}
	view, ok := push.HostEvent()
	if !ok {
		return TurnNone, "", ""
	}
	if c.sessionID != "" && push.SessionID != "" && push.SessionID != c.sessionID {
		return TurnNone, "", ""
	}
	switch {
	case view.Kind == contracthub.HostEventTurnStarted:
		var payload contracthub.TurnStartedPayload
		if len(view.Payload) > 0 {
			_ = json.Unmarshal(view.Payload, &payload)
		}
		c.running, c.turnID = true, payload.TurnID
		return TurnStarted, view.Kind, payload.TurnID
	case contracthub.IsTerminalTurnEvent(view.Kind):
		c.running, c.turnID = false, ""
		return TurnEnded, view.Kind, ""
	}
	return TurnNone, view.Kind, ""
}

// firstSeq 是一页首行的 Seq（空页 = 0）。
func firstSeq(rows []port.Row) uint64 {
	if len(rows) == 0 {
		return 0
	}
	return rows[0].Seq
}

// lastSeq 是一页末行的 Seq（空页 = 0；调用方保证页内升序）。
func lastSeq(rows []port.Row) uint64 {
	if len(rows) == 0 {
		return 0
	}
	return rows[len(rows)-1].Seq
}

// outsideBaseline 报告 seq 是否落在基线行区间 [first, last] 之外。
// first/last 都为 0（空基线）时整段都算"区间外"：没有基线可覆盖任何行。
func outsideBaseline(seq, first, last uint64) bool {
	if first == 0 && last == 0 {
		return true
	}
	return seq < first || seq > last
}

// seamLost 判定"请求的接缝已不存在且回执没带来任何更早的行"（B14）：
// 页里没有任何 `Seq < tailFirst` 的行。没有基线时这一页就是基线，不算接缝失效。
//
// `SeamFound` 由协议回执给出；`SeamFound=false` 在 `before_seq=0`（读最新一页）
// 时也是合法值，因此本判据必须同时看行区间，不能只看布尔位。
func (c *Cache) seamLost(page []port.Row) bool {
	if c.tailFirst == 0 {
		return false
	}
	for _, row := range page {
		if row.Seq < c.tailFirst {
			return false
		}
	}
	return true
}

// rebuildAnchor 按回执重建锚点（B14）：回执页就是新的基线，更早段作废。
func (c *Cache) rebuildAnchor(page port.HistoryPage) {
	c.rows = mergeRows(nil, page.Rows)
	c.tailFirst, c.tailLast = firstSeq(page.Rows), lastSeq(page.Rows)
	c.tailMore = page.Window.HasMore
	c.olderMore, c.paged = false, false
	c.rebuilt = true
}

// rowsBelow 只留 Seq 严格小于 ceiling 的行（ceiling = 0 表示没有上界）。
func rowsBelow(rows []port.Row, ceiling uint64) []port.Row {
	if ceiling == 0 || len(rows) == 0 {
		return rows
	}
	kept := make([]port.Row, 0, len(rows))
	for _, row := range rows {
		if row.Seq < ceiling {
			kept = append(kept, row)
		}
	}
	return kept
}

// mergeRows 是窗口行集合的**唯一**合并实现（B13）：把若干段行拼起来，按 `Seq`
// 稳定升序排序，同 `Seq` 只留一份——后出现的段更权威（调用方把基线放在最后一段，
// 编辑/压缩重排后同一行以基线为准）。
func mergeRows(segments ...[]port.Row) []port.Row {
	total := 0
	for _, segment := range segments {
		total += len(segment)
	}
	if total == 0 {
		return nil
	}
	merged := make([]port.Row, 0, total)
	for _, segment := range segments {
		merged = append(merged, segment...)
	}
	sort.SliceStable(merged, func(i, j int) bool { return merged[i].Seq < merged[j].Seq })
	out := merged[:0]
	for _, row := range merged {
		if len(out) > 0 && out[len(out)-1].Seq == row.Seq {
			out[len(out)-1] = row
			continue
		}
		out = append(out, row)
	}
	return out
}
