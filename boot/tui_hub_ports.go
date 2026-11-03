package boot

// tui_hub_ports.go 是 TUI 六个主端口的**线上实现**（wi-p4-tui-swap）：
// `boot/frontend_tui.go` 的装配表里，Snapshot / History / Interaction /
// Submission / Lifecycle / Events 六行绑的是本文件的类型，右值是 `driver/port`
// 的接口（线上方法的投影），不再是 `application.*` 的进程内 owner。
//
// 为什么适配器只能在装配层：`tui.Dependencies` 的端口形状是 TUI 自己的历史形状
// （`Snapshot() protocol.Snapshot` 无 ctx 无 error、`Subscribe` 返回
// `event.Subscription`），而 `driver/port` 是线上形状（每帧一次调用、错误显式）。
// 形状差异属于装配知识，`tui` 与 `driver/*` 两边都不该认识对方的类型。
//
// 四条纪律：
//  1. **快照是唯一的刷新入口**：事件到达只做"叫醒"（TUI 收到事件就重取快照），
//     不把帧载荷拼成本地增量——板上的快照才是事实，本地拼装迟早与它漂移。
//  2. **翻页接缝不重复**：`session.history` 的 before_seq 含接缝行（相邻页重叠
//     ≥1 行），合并时按 RowSeq 去重，窗口内不允许重复行也不允许空洞。
//  3. **翻过的历史不被快照冲掉**：`session.snapshot` 只回**最新一页**，所以本地把
//     窗口拆成"最新一页（tail）+ 往前翻到的更早行（older）"；快照刷新只换 tail，
//     older 原样保留——否则每按一次键就跳回最新，翻页等于没做。
//  4. **不猜回合运行态**：`Chat.Running` 由 `turn.*` 事件决定（D16），线上快照只给
//     会话进程级状态（dormant/active/idle…），这里不把 active 翻译成 running。
//     事件到达时由 `trackTurn`（`tui_hub_events.go`）记下回合起止：不记的话
//     TUI 的运行态分支永不进入，`turn.off` 端口在界面上**按不到**——接了却不可达，
//     等于没接。

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/kernel/event"
)

// TUIHubPorts 是 TUI 各端口背后的线上方法集：一个端口一个 owner，
// 由组合根按"这次连的是哪块板"装配（`DialTUIHub`）。
type TUIHubPorts struct {
	Catalog      port.Catalog      // session.list：列会话
	Reads        port.Reads        // session.snapshot / session.history：读面
	Answers      port.Answers      // interaction.answer：裁决
	Turns        port.Turns        // turn.on / turn.off：提交与中止
	Observations port.Observations // observer.register：推送
	// Subagents 是子代理读面（`execution.subagent_list`）：Alt+S 面板的列表 +
	// 详情读的是同一份索引投影（wi-m3-wire）。
	Subagents port.Subagents
}

// TUIHubOptions 是一次驱动会话的输入。
type TUIHubOptions struct {
	// SessionID 为空 = 首次取数时按 `session.list` 选**最近活跃**的会话
	// （"列会话 → 进会话"两次帧都在 `FrameLog` 里）。
	SessionID string
	// DriverID 写进 observer.register；空则用 "seelex-tui"。
	DriverID string
	// Out 是帧日志落点（nil = 丢弃）。帧级证据就出自这里：一行 = 一条线上帧。
	Out io.Writer
	// Now 仅供测试注入。
	Now func() time.Time
}

// TUIHub 同时实现 tui.SnapshotReader / EventReader / Submitter /
// InteractionWriter / TurnStopper / HistoryPager / SubagentLister 七个驱动端口。
type TUIHub struct {
	ports TUIHubPorts
	opts  TUIHubOptions
	now   func() time.Time

	mu          sync.Mutex
	sessionID   string
	title       string
	state       string
	tail        []port.Row // 最新一页（session.snapshot 回的窗口）
	older       []port.Row // 往前翻到的更早行（严格早于 tail）
	tailMore    bool       // 最新一页之前还有行
	olderMore   bool       // 已翻到的历史之前还有行
	windowSize  int
	interaction *port.Interaction
	lastErr     error
	last        protocol.Snapshot
	msgSeq      uint64
	// running / turnID 是**回合**运行态，只由 `turn.*` 事件驱动（D16：起止以事件
	// 为准，`turn.on` 的回执只表示受理）。见 `tui_hub_events.go` 的 `trackTurn`。
	running bool
	turnID  string

	subMu        sync.Mutex
	subscription event.Subscription

	logMu sync.Mutex
	lines []string
}

// tuiHubPorts 只是把"这些端口由同一个类型交出，不多不少"写进编译期。
// 子代理读面（`SubagentList`）不在 `tuiHubPorts` 的老清单里，但它是同一个类型
// 交出的第七个端口，一并钉住：少实现一个方法就编译不过，而不是等用户按到 Alt+S。
type tuiHubPorts interface {
	Snapshot(ctx context.Context) (protocol.Snapshot, error)
	Subscribe(buffer int) event.Subscription
	SubscribeSession(sessionID string, buffer int) (event.Subscription, error)
	Submit(ctx context.Context, text string) error
	Resolve(ctx context.Context, interactionID, optionID string) error
	CancelChat(ctx context.Context, requestID string) (bool, error)
	LoadMoreHistory(ctx context.Context, limit int) error
	LoadLatestHistory(ctx context.Context) error
	SubagentList(ctx context.Context, sessionID string) (contracthub.SubagentListResult, error)
}

var _ tuiHubPorts = (*TUIHub)(nil)

// NewTUIHub 装配一块板上的各个端口。ports 里缺项不是"降级"而是装配错误：
// 缺一格的端口只会在用户按到那个键时才炸，那时错误已经离装配现场很远了。
func NewTUIHub(ports TUIHubPorts, options TUIHubOptions) (*TUIHub, error) {
	// 关键端口缺失 = 装配错误，点名缺什么（D7：关键模块失败不许"继续跑"）。
	//
	// **边缘端口不在这里拦**：`Subagents` 缺失只让 Alt+S 子代理面板退场（面板自述
	// "未装配：<原因>"），其余功能照常——把它算成关键就是 D7 明令禁止的"把边缘当关键"。
	// 这里只管关键的那五条；边缘的缺失由 `TUIHub.SubagentList` 在真的被按到时如实报错。
	missing := make([]string, 0, 5)
	if ports.Catalog == nil {
		missing = append(missing, "Catalog(session.list)")
	}
	if ports.Reads == nil {
		missing = append(missing, "Reads(session.snapshot/session.history)")
	}
	if ports.Answers == nil {
		missing = append(missing, "Answers(interaction.answer)")
	}
	if ports.Turns == nil {
		missing = append(missing, "Turns(turn.on/turn.off)")
	}
	if ports.Observations == nil {
		missing = append(missing, "Observations(observer.register)")
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("boot: TUI 驱动端口缺装配: %s", strings.Join(missing, ", "))
	}
	if options.Out == nil {
		options.Out = io.Discard
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	if strings.TrimSpace(options.DriverID) == "" {
		options.DriverID = "seelex-tui"
	}
	return &TUIHub{ports: ports, opts: options, now: options.Now, sessionID: options.SessionID}, nil
}

// FrameLog 返回到目前为止的帧日志（有界，最近 512 行）。
func (h *TUIHub) FrameLog() []string {
	h.logMu.Lock()
	defer h.logMu.Unlock()
	out := make([]string, len(h.lines))
	copy(out, h.lines)
	return out
}

func (h *TUIHub) logf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	h.logMu.Lock()
	h.lines = append(h.lines, line)
	if len(h.lines) > 512 {
		h.lines = h.lines[len(h.lines)-512:]
	}
	h.logMu.Unlock()
	if h.opts.Out != nil {
		fmt.Fprintln(h.opts.Out, line)
	}
}

// Err 返回最近一次取数失败的原因（nil = 上一帧读成功）。
func (h *TUIHub) Err() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lastErr
}

// SessionID 返回当前驱动会话（空 = 还没选过）。
func (h *TUIHub) SessionID() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sessionID
}

// enterSession 是"进会话"的唯一入口：空 sessionID 时先 `session.list`，
// 再按最近活跃挑一行（同一份索引口径：LastActiveAt，缺失回退 UpdatedAt）。
func (h *TUIHub) enterSession(ctx context.Context) (string, error) {
	h.mu.Lock()
	selected := h.sessionID
	h.mu.Unlock()
	if selected != "" {
		return selected, nil
	}
	h.logf("→ session.list（列会话）")
	entries, err := h.ports.Catalog.ListSessions(ctx)
	if err != nil {
		return "", fmt.Errorf("session.list 失败: %w", err)
	}
	if len(entries) == 0 {
		return "", fmt.Errorf("板上没有会话（session.list 回 0 行）")
	}
	chosen := entries[0]
	for _, entry := range entries[1:] {
		if activityOf(entry).After(activityOf(chosen)) {
			chosen = entry
		}
	}
	h.logf("← session.list %d 行 → 进会话 session=%s title=%q state=%s（最近活跃）",
		len(entries), chosen.SessionID, chosen.Title, chosen.State)
	h.mu.Lock()
	h.sessionID = chosen.SessionID
	h.mu.Unlock()
	return chosen.SessionID, nil
}

func activityOf(summary port.SessionSummary) time.Time {
	if !summary.LastActiveAt.IsZero() {
		return summary.LastActiveAt
	}
	return summary.UpdatedAt
}

// Snapshot 读会话的最新一页（`session.snapshot`），与已翻到的历史拼成窗口。
//
// 失败时**两件事一起做**（D21）：把上一帧一起交回去、并把 error 往上报。上一帧是
// 为了不让整块对话区瞬间清空（"内容丢了"看起来像数据被删，而真相只是一次读失败）；
// error 是为了让"刷新失败"与"刷新成功"不再长得一模一样——沿用上一帧是调用方的
// 决定（`tui.readSnapshot` 会停帧并在状态行写原因），不是这里替它决定。
func (h *TUIHub) Snapshot(ctx context.Context) (protocol.Snapshot, error) {
	if err := h.refresh(ctx); err != nil {
		h.mu.Lock()
		h.lastErr = err
		last := h.last
		h.mu.Unlock()
		h.logf("✗ session.snapshot 失败（保留上一帧 %d 行）: %v", len(last.Conversation), err)
		return last, fmt.Errorf("session.snapshot 失败: %w", err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.last, nil
}

func (h *TUIHub) refresh(ctx context.Context) error {
	sessionID, err := h.enterSession(ctx)
	if err != nil {
		return err
	}
	snapshot, err := h.ports.Reads.Snapshot(ctx, sessionID, 0)
	if err != nil {
		return err
	}
	h.logf("← session.snapshot session=%s rows=[%s] window=%d has_more=%v interaction=%v",
		sessionID, rowRange(snapshot.Rows), snapshot.Window.WindowSize, snapshot.Window.HasMore,
		snapshot.Interaction != nil)
	h.mu.Lock()
	h.tail = snapshot.Rows
	h.tailMore = snapshot.Window.HasMore
	if snapshot.Window.WindowSize > 0 {
		h.windowSize = snapshot.Window.WindowSize
	}
	// older 里已被 tail 覆盖的行（编辑/压缩后序号重排）必须丢掉，否则同一行会进两次。
	h.older = trimOlder(h.older, h.tail)
	h.title = snapshot.Title
	h.state = snapshot.State
	h.interaction = snapshot.Interaction
	h.lastErr = nil
	h.last = h.project()
	h.logf("  窗口 older=%d tail=%d 行 → 投影 %d 行", len(h.older), len(h.tail), len(h.last.Conversation))
	h.mu.Unlock()
	return nil
}

// trimOlder 丢掉 older 里已经出现在 tail 中的行（按 RowSeq 判重）。
func trimOlder(older, tail []port.Row) []port.Row {
	if len(older) == 0 || len(tail) == 0 {
		return older
	}
	first := tail[0].Seq
	kept := make([]port.Row, 0, len(older))
	for _, row := range older {
		if row.Seq < first {
			kept = append(kept, row)
		}
	}
	return kept
}

// project 把窗口投影成 `protocol.Snapshot`。调用方持 h.mu。
func (h *TUIHub) project() protocol.Snapshot {
	rows := h.window()
	messages := make([]protocol.Message, 0, len(rows))
	olderSet := make(map[uint64]struct{}, len(h.older))
	for _, row := range h.older {
		olderSet[row.Seq] = struct{}{}
	}
	visible, olderVisible := 0, 0
	for _, row := range rows {
		messages = append(messages, protocol.Message{
			ID: row.ID, Role: row.Role, Content: row.Content,
			CreatedAt: row.At, EventSeq: row.Seq,
		})
		if row.Role == "system" {
			continue
		}
		visible++
		if _, ok := olderSet[row.Seq]; ok {
			olderVisible++
		}
	}
	// TUI 判"窗口是否已离开尾部"的口径是 `HistoryOffset + 可见行 < TotalMessages`
	// （`tui.Model.windowed`），而线上快照不回会话总行数。这里用"已翻到的更早可见行"
	// 当偏移、用 has_more 补一行：两者都在回答"还有没加载的更早行"，判据等价。
	total := visible
	if h.hasMore() {
		total++
	}
	snapshot := protocol.Snapshot{
		Session:            protocol.SessionState{ID: h.sessionID, Name: h.title, Status: sessionStatusOf(h.state)},
		Conversation:       messages,
		Chat:               protocol.ChatState{Running: h.running, RequestID: h.turnID},
		HistoryOffset:      olderVisible,
		TotalMessages:      total,
		HasMoreHistory:     h.hasMore(),
		ConversationWindow: h.windowSize,
	}
	if h.interaction != nil {
		options := make([]protocol.InteractionOption, 0, len(h.interaction.Options))
		for _, option := range h.interaction.Options {
			options = append(options, protocol.InteractionOption{ID: option.ID, Label: option.Label})
		}
		snapshot.Interaction = &protocol.Interaction{
			ID: h.interaction.ID, SessionID: h.sessionID, Kind: "approval",
			Question: h.interaction.Question, Risk: h.interaction.Risk,
			ToolName: h.interaction.ToolName, Preview: h.interaction.Preview,
			Options: options, OpenedAt: h.now().UTC(), Timeout: h.interaction.Timeout,
		}
	}
	return snapshot
}

// window 返回"更早的历史 + 最新一页"的完整窗口（按 Seq 升序）。
func (h *TUIHub) window() []port.Row {
	if len(h.older) == 0 {
		return h.tail
	}
	rows := make([]port.Row, 0, len(h.older)+len(h.tail))
	rows = append(rows, h.older...)
	rows = append(rows, h.tail...)
	return rows
}

// hasMore 报告"窗口之前还有没加载的行"：翻过页就问翻页回执，没翻过就问快照。
func (h *TUIHub) hasMore() bool {
	if len(h.older) > 0 {
		return h.olderMore
	}
	return h.tailMore
}

// sessionStatusOf 只做**进程级**状态到展示词的映射：回合级 running 由 turn.* 事件
// 负责（D16），因此 active 不等于 running，不在这里被翻译成它。
func sessionStatusOf(state string) protocol.SessionStatus {
	switch state {
	case "starting", "stopping":
		return protocol.SessionStatusRestoring
	case "crashed":
		return protocol.SessionStatusUnknown
	default:
		return protocol.SessionStatusIdle
	}
}

// LoadMoreHistory 向前翻一页（`session.history`），把接缝行去重后并入窗口。
//
// 步长来自 TUI（自动翻页取 1/4 窗）；before_seq 取当前窗口首行的 RowSeq——
// 协议保证它是**含接缝**的，所以相邻页必然重叠 1 行，窗口里不会出现空洞。
func (h *TUIHub) LoadMoreHistory(ctx context.Context, limit int) error {
	h.mu.Lock()
	sessionID := h.sessionID
	rows := h.window()
	before := uint64(0)
	if len(rows) > 0 {
		before = rows[0].Seq
	}
	h.mu.Unlock()
	if before == 0 {
		return h.LoadLatestHistory(ctx)
	}
	h.logf("→ session.history session=%s before_seq=%d limit=%d", sessionID, before, limit)
	page, err := h.ports.Reads.History(ctx, sessionID, before, limit)
	if err != nil {
		h.logf("✗ session.history 失败: %v", err)
		return err
	}
	h.logf("← session.history rows=[%s] seam_found=%v has_more=%v",
		rowRange(page.Rows), page.Window.SeamFound, page.Window.HasMore)
	h.mu.Lock()
	defer h.mu.Unlock()
	merged, added := mergeRows(page.Rows, h.older, h.tail)
	h.older = merged
	h.olderMore = page.Window.HasMore
	if page.Window.WindowSize > 0 {
		h.windowSize = page.Window.WindowSize
	}
	h.last = h.project()
	h.logf("合并后窗口=[%s] 新增=%d 行（接缝行只留一份） has_more=%v",
		rowRange(h.window()), added, h.hasMore())
	return nil
}

// LoadLatestHistory 回到最新一页：丢掉翻过的历史，窗口回到 tail。
func (h *TUIHub) LoadLatestHistory(ctx context.Context) error {
	h.mu.Lock()
	h.older, h.olderMore = nil, false
	h.mu.Unlock()
	return h.refresh(ctx)
}

// mergeRows 把新一页并到历史段前面：接缝行（页里同时属于更早窗口的那一行）
// 与已被 tail 覆盖的行都不重复进历史段，结果按 Seq 升序。
// 返回新的历史段与真正新增的行数。
func mergeRows(page, older, tail []port.Row) ([]port.Row, int) {
	if len(page) == 0 {
		return older, 0
	}
	// ceiling = 历史段下端：>= ceiling 的行属于"已经在本窗口里"的部分（含接缝行）。
	ceiling := uint64(0)
	if len(older) > 0 {
		ceiling = older[0].Seq
	} else if len(tail) > 0 {
		ceiling = tail[0].Seq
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

// SubagentList 读某个会话名下的子代理摘要（`execution.subagent_list`）。
//
// 它是 `tui.SubagentLister` 的线上实现（Alt+S 面板的数据源），三条口径：
//   - **会话名可以留空**：面板可能在还没取到快照时被打开，空名在这里按
//     `enterSession` 的同一口径解析（`session.list` → 最近活跃），而不是把空串发给
//     板子换回一条 `BAD_FRAME`；
//   - **不缓存**：列表与详情读的是同一份索引投影（进度由
//     `host.subsession.progress` 维护进摘要），本地再存一份就多一处会漂的副本；
//   - **错误原样交回**：TUI 要把"板子不在了"与"这个会话没有子代理"画成两种文案
//     （`tui/subagents.go` 的三态），在这里包一层就会把两个分支压成一个。
func (h *TUIHub) SubagentList(ctx context.Context, sessionID string) (contracthub.SubagentListResult, error) {
	// 边缘端口缺失：如实报一句"未装配"，不当成空列表（空列表 = 这个会话没有子代理，
	// 是合法常态；两者在面板上是两种文案）。这就是 D7 对边缘模块的要求——
	// 兜底顶着，但必须说出原因。
	if h.ports.Subagents == nil {
		return contracthub.SubagentListResult{}, errors.New(
			"boot: 子代理面板未装配（这块板子/这次装配没有 execution.subagent_list 端口）")
	}
	if strings.TrimSpace(sessionID) == "" {
		resolved, err := h.enterSession(ctx)
		if err != nil {
			h.logf("✗ execution.subagent_list 无法确定会话: %v", err)
			return contracthub.SubagentListResult{}, err
		}
		sessionID = resolved
	}
	h.logf("→ execution.subagent_list session=%s", sessionID)
	result, err := h.ports.Subagents.SubagentList(ctx, sessionID)
	if err != nil {
		h.logf("✗ execution.subagent_list 失败 session=%s: %v", sessionID, err)
		return contracthub.SubagentListResult{}, err
	}
	h.logf("← execution.subagent_list session=%s subsessions=%d [%s]",
		result.SessionID, len(result.Subsessions), subagentSummaryLine(result.Subsessions))
	return result, nil
}

// subagentSummaryLine 把摘要列表压成一行帧日志：sub_id / state / seq 都在，
// 面板上看到的三格与帧日志里的是同一份读数。
func subagentSummaryLine(subsessions []contracthub.SubsessionSummary) string {
	if len(subsessions) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(subsessions))
	for _, summary := range subsessions {
		state := strings.TrimSpace(summary.State)
		if state == "" {
			state = "未上报"
		}
		parts = append(parts, fmt.Sprintf("%s/%s/seq=%d", summary.SubID, state, summary.Seq))
	}
	return strings.Join(parts, " ")
}

// Submit 投一条输入（`turn.on`）。回执只表示受理（D16）——真实起止看 turn.* 事件。
func (h *TUIHub) Submit(ctx context.Context, text string) error {
	sessionID, err := h.enterSession(ctx)
	if err != nil {
		return err
	}
	h.logf("→ turn.on session=%s chars=%d", sessionID, len(text))
	receipt, err := h.ports.Turns.StartTurn(ctx, port.TurnRequest{
		SessionID: sessionID, ClientMsgID: h.nextMsgID("turn"), Text: text,
	})
	if err != nil {
		h.logf("✗ turn.on 失败: %v", err)
		return err
	}
	h.logf("← turn.on accepted=%v turn_id=%s seq=%d", receipt.Accepted, receipt.TurnID, receipt.Seq)
	if !receipt.Accepted {
		return fmt.Errorf("板上没有受理这条输入（turn.on accepted=false）")
	}
	return nil
}

// Resolve 裁决一条待决项（`interaction.answer`）。
func (h *TUIHub) Resolve(ctx context.Context, interactionID, optionID string) error {
	h.mu.Lock()
	sessionID := h.sessionID
	h.mu.Unlock()
	if optionID == "__CANCEL__" {
		// 线上协议只有"选一个已列出的选项"这一条裁决路径；把取消伪装成某个
		// option_id 会让板子去解释一个不存在的选项。取消语义留给 HITL 批（P5）。
		return fmt.Errorf("驱动端口未定义取消语义；请选择具体选项（P5 的 HITL 面补）")
	}
	h.logf("→ interaction.answer session=%s decision=%s option=%s", sessionID, interactionID, optionID)
	receipt, err := h.ports.Answers.AnswerInteraction(ctx, port.AnswerRequest{
		SessionID: sessionID, InteractionID: interactionID, OptionID: optionID,
		ClientMsgID: h.nextMsgID("answer"),
	})
	if err != nil {
		h.logf("✗ interaction.answer 失败: %v", err)
		return err
	}
	h.logf("← interaction.answer accepted=%v decision=%s seq=%d", receipt.Accepted, receipt.InteractionID, receipt.Seq)
	if !receipt.Accepted {
		return fmt.Errorf("板子没有受理这条裁决（interaction.answer accepted=false）")
	}
	return nil
}

// CancelChat 中止回合（`turn.off`，模式缺省 = interrupt）。
//
// D21：这条真动作有四种失败——没有可用会话（还没收到 session.snapshot）、turn.off 调用
// 失败、板子回执 accepted=false。它们各自给出原因而不是统一回 false：`false` 只能说明
// "没停成"，说不出为什么，TUI 就只能"按了没反应"。
func (h *TUIHub) CancelChat(ctx context.Context, requestID string) (bool, error) {
	h.mu.Lock()
	sessionID := h.sessionID
	h.mu.Unlock()
	if sessionID == "" {
		return false, fmt.Errorf("驱动端口没有可用会话（尚未收到 session.snapshot）：无法 turn.off")
	}
	h.logf("→ turn.off session=%s turn=%q mode=%s", sessionID, requestID, port.TurnOffInterrupt)
	receipt, err := h.ports.Turns.StopTurn(ctx, port.StopRequest{
		SessionID: sessionID, ClientMsgID: h.nextMsgID("stop"), TurnID: requestID,
		Mode: port.TurnOffInterrupt,
	})
	if err != nil {
		h.logf("✗ turn.off 失败: %v", err)
		return false, fmt.Errorf("turn.off 失败: %w", err)
	}
	h.logf("← turn.off accepted=%v seq=%d", receipt.Accepted, receipt.Seq)
	if !receipt.Accepted {
		return false, fmt.Errorf("板子没有受理这次 turn.off（accepted=false）")
	}
	return true, nil
}

func (h *TUIHub) nextMsgID(prefix string) string {
	h.mu.Lock()
	h.msgSeq++
	serial := h.msgSeq
	h.mu.Unlock()
	return fmt.Sprintf("%s-%s-%d", prefix, h.opts.DriverID, serial)
}

// rowRange 把一页行压成 "[首..末]" 供帧日志读（空页给 "-"）。
func rowRange(rows []port.Row) string {
	if len(rows) == 0 {
		return "-"
	}
	return fmt.Sprintf("%d..%d", rows[0].Seq, rows[len(rows)-1].Seq)
}
