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
//	B6  刷新只换最新一页：`ApplySnapshot` 写 `tail`/`tailMore`/`windowSize`，
//	    `older` 原样保留——翻过的历史不能被下一次刷新抹掉，否则每按一次键就跳回最新。
//	B7  被 `tail` 覆盖的旧行要丢：`older` 里 `Seq >= tail[0].Seq` 的行丢掉
//	    （编辑/压缩后序号重排会让同一行进两次）。
//	B8  接缝行只留一份（**唯一一处去重**）：合并时 `ceiling = older[0].Seq`
//	    （`older` 空则 `tail[0].Seq`），页里 `Seq >= ceiling` 的行属于"窗口已有部分"
//	    →丢；再按 `Seq` 去重 `older` 已有的；结果按 `Seq` 升序。翻页回执
//	    has_more 记进 `olderMore`，`WindowSize > 0` 时覆盖窗口口径。
//	B9  回到最新一页：`ClearOlder` 只清 `older`/`olderMore`（窗口回 `tail`）；
//	    "要不要顺手读一次板"留在前端。
//	B10 翻页坐标：`WindowFirstSeq`（整个窗口首行，**含**最新页）/
//	    `OlderFirstSeq`（更早段首行，没有更早段 = 0）。
//	B11 回合态折叠：只认 `event` 推送里解得出的宿主事件；`turn.started` →
//	    `running=true` + `turn_id`；终态（`IsTerminalTurnEvent`）→ `false` + `""`；
//	    跨会话的帧不改当前视图（当前会话非空、帧自带会话非空、两者不等 → 忽略）。
//	B12 尾部追加（B3 catchup 合并）：`ExtendTail` 把书签之后的持久行接在 tail
//	    末尾，`Seq` 严格大于窗口末行才收（重复补读/与实时交叠只进一次）。
//	    交回"发生了什么"，让前端记它自己那行日志（日志文案两边不同）。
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

	// tail 是最新一页（`session.snapshot` 回的窗口），older 是往前翻到的更早行。
	tail  []port.Row
	older []port.Row

	tailMore   bool
	olderMore  bool
	windowSize int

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
	c.tail, c.older = nil, nil
	c.tailMore, c.olderMore = false, false
}

// ApplySnapshot 记下最新一页，并把更早段里已被它覆盖的行丢掉（B6/B7）。
//
// 调用点：前端每次读回 `session.snapshot` 之后。older 只被裁剪、不被换掉——
// "翻过的历史不被快照冲掉"就是这一行的意思。
func (c *Cache) ApplySnapshot(snapshot port.Snapshot) {
	if c == nil {
		return
	}
	c.tail = snapshot.Rows
	c.tailMore = snapshot.Window.HasMore
	if snapshot.Window.WindowSize > 0 {
		c.windowSize = snapshot.Window.WindowSize
	}
	c.older = rowsBelow(c.older, firstSeq(c.tail))
}

// MergePage 把向前翻到的一页并进更早段（B8）：接缝行只留一份，结果按 Seq 升序。
//
// 交回真正新增的行数（帧日志用；0 = 这一页全落在窗口已有区间里）。
func (c *Cache) MergePage(page port.HistoryPage) int {
	if c == nil {
		return 0
	}
	c.olderMore = page.Window.HasMore
	if page.Window.WindowSize > 0 {
		c.windowSize = page.Window.WindowSize
	}
	var added int
	c.older, added = mergeOlder(page.Rows, c.older, c.tail)
	return added
}

// ExtendTail 把晚于窗口末尾的行追加进最新一页（B12，B3 catchup 合并的唯一入口）。
//
// 场景：`session.attach` 的补读页是书签之后的持久行——它们晚于基线快照的窗口，
// 属于 tail 的新尾巴。只接 `Seq` 严格大于窗口末行（含去重：重复补读/补读与实时
// 事件交叠时，同一条行只进一次）；乱序进来的旧行丢掉（catchup 语义保证升序，
// 乱序 = 调用方 bug，宁可丢也不把窗口排乱）。
//
// 交回真正追加的行数。
func (c *Cache) ExtendTail(rows []port.Row) int {
	if c == nil || len(rows) == 0 {
		return 0
	}
	ceiling := uint64(0)
	if len(c.tail) > 0 {
		ceiling = c.tail[len(c.tail)-1].Seq
	}
	added := 0
	for _, row := range rows {
		if row.Seq <= ceiling {
			continue
		}
		c.tail = append(c.tail, row)
		ceiling = row.Seq
		added++
	}
	return added
}

// ClearOlder 回到最新一页（B9）：丢掉翻过的历史，窗口回 `tail`。
func (c *Cache) ClearOlder() {
	if c == nil {
		return
	}
	c.older, c.olderMore = nil, false
}

// Older 交回更早段（升序；接缝行已去重、已按最新一页裁剪）。
func (c *Cache) Older() []port.Row {
	if c == nil {
		return nil
	}
	return c.older
}

// Tail 交回最新一页。
func (c *Cache) Tail() []port.Row {
	if c == nil {
		return nil
	}
	return c.tail
}

// Window 交回"更早段 + 最新一页"的完整窗口（按 Seq 升序）。
func (c *Cache) Window() []port.Row {
	if c == nil {
		return nil
	}
	if len(c.older) == 0 {
		return c.tail
	}
	rows := make([]port.Row, 0, len(c.older)+len(c.tail))
	rows = append(rows, c.older...)
	rows = append(rows, c.tail...)
	return rows
}

// WindowSize 是板子的窗口口径（0 = 板还没说过）。
func (c *Cache) WindowSize() int {
	if c == nil {
		return 0
	}
	return c.windowSize
}

// HasMore 报告"窗口之前还有没加载的行"（B3）：翻过页问翻页回执，没翻过问快照。
func (c *Cache) HasMore() bool {
	if c == nil {
		return false
	}
	if len(c.older) > 0 {
		return c.olderMore
	}
	return c.tailMore
}

// WindowFirstSeq 是整个窗口首行的 Seq（含最新页；窗口空 = 0，B10）。
func (c *Cache) WindowFirstSeq() uint64 {
	if c == nil {
		return 0
	}
	if len(c.older) > 0 {
		return c.older[0].Seq
	}
	return firstSeq(c.tail)
}

// OlderFirstSeq 是更早段首行的 Seq（没有更早段 = 0，B10）。
func (c *Cache) OlderFirstSeq() uint64 {
	if c == nil {
		return 0
	}
	return firstSeq(c.older)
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

// mergeOlder 把新一页并到更早段前面：接缝行（页里落到窗口已有区间的行）与
// 已被 tail 覆盖的行都不重复进更早段，结果按 Seq 升序。交回新的更早段与真正
// 新增的行数。
func mergeOlder(page, older, tail []port.Row) ([]port.Row, int) {
	if len(page) == 0 {
		return older, 0
	}
	// ceiling = 窗口已有部分的下端：>= ceiling 的行属于"已经在窗口里的部分"
	// （含接缝行：协议保证相邻页重叠 ≥1 行）。
	ceiling := firstSeq(older)
	if ceiling == 0 {
		ceiling = firstSeq(tail)
	}
	seen := make(map[uint64]struct{}, len(older))
	for _, row := range older {
		seen[row.Seq] = struct{}{}
	}
	merged := make([]port.Row, 0, len(page)+len(older))
	added := 0
	for _, row := range page {
		if ceiling > 0 && row.Seq >= ceiling {
			continue
		}
		if _, ok := seen[row.Seq]; ok {
			continue
		}
		merged = append(merged, row)
		added++
	}
	merged = append(merged, older...)
	sort.SliceStable(merged, func(i, j int) bool { return merged[i].Seq < merged[j].Seq })
	return merged, added
}
