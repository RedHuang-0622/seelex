package tui

// driver_client.go 是 TUI 对统一驱动端口的**前端适配实现**：
// `boot/frontend_tui.go` 的装配表里，Snapshot / History / Interaction /
// Submission / Lifecycle / Events 六行绑的是本文件的类型，右值是 `driver/port`
// 的接口（线上方法的投影），不再是 `application.*` 的进程内 owner。
//
// 端口**从哪来**只有一处：`boot/driver_ports.go` 的 `DriverPorts`。本文件只负责
// "把线上形状翻译成 TUI 的历史形状"，不再持有
// "哪个端口由谁交"的表，也不自己判关键/边缘——那是 `DriverPorts.Critical/Optional`
// 的分级表，一份。
//
// 为什么适配器只能在装配层：`tui.Dependencies` 的端口形状是 TUI 自己的历史形状
// （`Snapshot() protocol.Snapshot` 无 ctx 无 error、`Subscribe` 返回事件通道），
// 而 `driver/port` 是线上形状（每帧一次调用、错误显式）。
// 形状差异属于装配知识，`tui` 与 `driver/*` 两边都不该认识对方的类型。
//
// 四条纪律：
//  1. **快照是唯一的刷新入口**：事件到达只做"叫醒"（TUI 收到事件就重取快照），
//     不把帧载荷拼成本地增量——板上的快照才是事实，本地拼装迟早与它漂移。
//  2. **翻页接缝不重复**：`session.history` 的 before_seq 含接缝行（相邻页重叠
//     ≥1 行），合并时按 RowSeq 去重，窗口内不允许重复行也不允许空洞
//     （规则在 `driver/boardview` 的 B8，与 GUI 共用一份）。
//  3. **翻过的历史不被快照冲掉**：`session.snapshot` 只回**最新一页**，所以本地把
//     窗口拆成"最新一页（tail）+ 往前翻到的更早行（older）"；快照刷新只换 tail，
//     older 原样保留——否则每按一次键就跳回最新，翻页等于没做（`boardview` B6/B7）。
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
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/boardview"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// DriverOptions 是一次 TUI 驱动会话的输入。
type DriverOptions struct {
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

// DriverClient 同时实现 SnapshotReader / EventReader / Submitter /
// InteractionWriter / TurnStopper / HistoryPager / SubagentLister 七个驱动端口。
type DriverClient struct {
	ports DriverPortSet
	opts  DriverOptions
	now   func() time.Time

	mu sync.Mutex
	// view 是**视图缓存**：视图会话 + 翻页窗口（tail/older/more/窗口口径）+
	// 回合运行态。规则只在 `driver/boardview` 一份——GUI 的 `gui.DriverView`
	// 用的是同一份（那个包的注释里是逐条抽出来的行为清单 B1..B11 与差异 D1..D9）。
	// 本文件剩下的只有"线上形状 → TUI 历史形状"的投影。
	view        boardview.Cache
	title       string
	state       string
	interaction *port.Interaction
	lastErr     error
	last        protocol.Snapshot
	msgSeq      uint64

	subMu sync.Mutex
	// events 是本连接唯一的事件通道（`Dependencies.Events` 交回的那条）：
	// 非 nil = 观察者已注册（一次注册，见 driver_events.go）。
	events chan protocol.Event

	logMu sync.Mutex
	lines []string
}

// driverClientPorts 只是把"这些端口由同一个类型交出，不多不少"写进编译期。
// 子代理读面（`SubagentList`）不在旧清单里，但它是同一个类型
// 交出的第七个端口，一并钉住：少实现一个方法就编译不过，而不是等用户按到 Alt+S。
type driverClientPorts interface {
	Snapshot(ctx context.Context) (protocol.Snapshot, error)
	Subscribe(buffer int) <-chan protocol.Event
	SubscribeSession(sessionID string, buffer int) (<-chan protocol.Event, error)
	Submit(ctx context.Context, text string) error
	Resolve(ctx context.Context, interactionID, optionID string) error
	CancelChat(ctx context.Context, requestID string) (bool, error)
	LoadMoreHistory(ctx context.Context, limit int) error
	LoadLatestHistory(ctx context.Context) error
	SubagentList(ctx context.Context, sessionID string) (contracthub.SubagentListResult, error)
	ListScheduledTasksFor(ctx context.Context, sessionID string) ([]dto.ScheduledTaskStatus, error)
}

var _ driverClientPorts = (*DriverClient)(nil)

// 编译期断言：DriverClient 交出的定时任务读面是整张 `port.ScheduledTaskActions`
// （Dependencies.ScheduledTasks 的形状，见 dependencies.go 的 alias 注释）——
// 少实现一格就编译不过，而不是等用户在侧栏里按到一个不存在的方法。
var _ port.ScheduledTaskActions = (*DriverClient)(nil)

// NewDriverClient 装配 TUI 对统一端口的消费视图。关键/边缘端口分级由组合根在
// 调用前判定；本函数只构造前端本地视图，不替 hub 再做一次装配裁决。
func NewDriverClient(ports DriverPortSet, options DriverOptions) *DriverClient {
	if options.Out == nil {
		options.Out = io.Discard
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	if strings.TrimSpace(options.DriverID) == "" {
		options.DriverID = "seelex-tui"
	}
	hub := &DriverClient{ports: ports, opts: options, now: options.Now}
	// 初值只是个起点：空 = 首次取数时按 `session.list` 选最近活跃（enterSession）。
	hub.view.Select(options.SessionID)
	// 边缘格缺失：降级可用 + 明确提示（原因由分级表给出，这里只负责说出来）。
	return hub
}

// FrameLog 返回到目前为止的帧日志（有界，最近 512 行）。
func (h *DriverClient) FrameLog() []string {
	h.logMu.Lock()
	defer h.logMu.Unlock()
	out := make([]string, len(h.lines))
	copy(out, h.lines)
	return out
}

func (h *DriverClient) logf(format string, args ...any) {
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
func (h *DriverClient) Err() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lastErr
}

// SessionID 返回当前驱动会话（空 = 还没选过）。
func (h *DriverClient) SessionID() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.view.SessionID()
}

// Select 切换 TUI 的视图会话；旧会话的翻页窗口随视图一起作废。
func (h *DriverClient) Select(sessionID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.view.Select(sessionID)
}

// enterSession 是"进会话"的唯一入口：空 sessionID 时先 `session.list`，
// 再按最近活跃挑一行（同一份索引口径：LastActiveAt，缺失回退 UpdatedAt）。
func (h *DriverClient) enterSession(ctx context.Context) (string, error) {
	h.mu.Lock()
	selected := h.view.SessionID()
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
		// 空板不是错误：全新的 store 上第一条会话只能由前端自己建。
		// 之前这里直接报「板上没有会话」，于是首次启动既读不到快照、也发不出第一条输入
		// （/new 也会回到同一个入口）。headless 的 driverDraft 走同一条 create→resume。
		return h.beginFirstSession(ctx)
	}
	// 自动选会话与列表同一判据（B8-1/E11）：下级会话不进候选，否则最近活跃的下级
	// 会把 TUI 拉进一个不该作为主视图的会话。判据只有 sidebar.go 的 sessionRowVisible。
	visible := make([]port.SessionSummary, 0, len(entries))
	for _, entry := range entries {
		if sessionRowVisible(entry.IsSubsession) {
			visible = append(visible, entry)
		}
	}
	if len(visible) == 0 {
		return "", fmt.Errorf("session.list 只有下级会话（%d 行），没有可自动进入的顶层会话", len(entries))
	}
	entries = visible
	chosen := entries[0]
	for _, entry := range entries[1:] {
		if activityOf(entry).After(activityOf(chosen)) {
			chosen = entry
		}
	}
	h.logf("← session.list %d 行 → 进会话 session=%s title=%q state=%s（最近活跃）",
		len(entries), chosen.SessionID, chosen.Title, chosen.State)
	h.mu.Lock()
	h.view.Select(chosen.SessionID)
	h.mu.Unlock()
	return chosen.SessionID, nil
}

// beginFirstSession 在板上零会话时建出第一条并进会话。
//
// 顺序与 headless 的 driverDraft 一致：create（拿板子索引里那一行，ID 由板子生成）
// → resume（新记录没有宿主，不唤醒的话首条 chat 落不到人）→ Select。
// 这里**不写标题**给模型看：标题由首个回合按内容改，前端不猜。
func (h *DriverClient) beginFirstSession(ctx context.Context) (string, error) {
	if h.ports.Lifecycle == nil {
		return "", fmt.Errorf("板上没有会话，且未装配 session.create（port.SessionLifecycle）——无法建第一条会话")
	}
	h.logf("→ session.create（空板首条）")
	receipt, err := h.ports.Lifecycle.CreateSession(ctx, port.CreateSessionRequest{})
	if err != nil {
		return "", fmt.Errorf("空板引导：session.create 失败: %w", err)
	}
	sessionID := strings.TrimSpace(receipt.Session.SessionID)
	if sessionID == "" {
		return "", fmt.Errorf("空板引导：session.create 回执没有 session_id")
	}
	h.logf("← session.create session=%s created=%v", sessionID, receipt.Created)
	if _, err := h.ports.Lifecycle.ResumeSession(ctx, sessionID); err != nil {
		return "", fmt.Errorf("空板引导：唤醒新会话 %s 失败: %w", sessionID, err)
	}
	h.mu.Lock()
	h.view.Select(sessionID)
	h.mu.Unlock()
	return sessionID, nil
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
func (h *DriverClient) Snapshot(ctx context.Context) (protocol.Snapshot, error) {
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

func (h *DriverClient) refresh(ctx context.Context) error {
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
	// 最新一页进门、更早段按它裁剪，都由视图缓存按同一条规则做（boardview B6/B7）。
	h.view.ApplySnapshot(snapshot)
	h.title = snapshot.Title
	h.state = snapshot.State
	h.interaction = snapshot.Interaction
	h.lastErr = nil
	h.last = h.project()
	h.logf("  窗口 older=%d tail=%d 行 → 投影 %d 行",
		len(h.view.Older()), len(h.view.Tail()), len(h.last.Conversation))
	h.mu.Unlock()
	return nil
}

// project 把窗口投影成 `protocol.Snapshot`。调用方持 h.mu。
func (h *DriverClient) project() protocol.Snapshot {
	rows := h.view.Window()
	messages := make([]protocol.Message, 0, len(rows))
	olderSet := make(map[uint64]struct{}, len(h.view.Older()))
	for _, row := range h.view.Older() {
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
	running, turnID := h.view.Running()
	// TUI 判"窗口是否已离开尾部"的口径是 `HistoryOffset + 可见行 < TotalMessages`
	// （`tui.Model.windowed`），而线上快照不回会话总行数。这里用"已翻到的更早可见行"
	// 当偏移、用 has_more 补一行：两者都在回答"还有没加载的更早行"，判据等价。
	total := visible
	if h.view.HasMore() {
		total++
	}
	sessionID := h.view.SessionID()
	snapshot := protocol.Snapshot{
		Session:            protocol.SessionState{ID: sessionID, Name: h.title, Status: sessionStatusOf(h.state)},
		Conversation:       messages,
		Chat:               protocol.ChatState{Running: running, RequestID: turnID},
		HistoryOffset:      olderVisible,
		TotalMessages:      total,
		HasMoreHistory:     h.view.HasMore(),
		ConversationWindow: h.view.WindowSize(),
	}
	if h.interaction != nil {
		options := make([]protocol.InteractionOption, 0, len(h.interaction.Options))
		for _, option := range h.interaction.Options {
			options = append(options, protocol.InteractionOption{ID: option.ID, Label: option.Label})
		}
		snapshot.Interaction = &protocol.Interaction{
			ID: h.interaction.ID, SessionID: sessionID, Kind: "approval",
			Question: h.interaction.Question, Risk: h.interaction.Risk,
			ToolName: h.interaction.ToolName, Preview: h.interaction.Preview,
			Options: options, OpenedAt: h.now().UTC(), Timeout: h.interaction.Timeout,
		}
	}
	return snapshot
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
func (h *DriverClient) LoadMoreHistory(ctx context.Context, limit int) error {
	h.mu.Lock()
	sessionID := h.view.SessionID()
	before := h.view.WindowFirstSeq()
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
	// 接缝行去重 + 按 Seq 升序 + 记账 has_more 都在视图缓存里（boardview B8）。
	added := h.view.MergePage(page)
	h.last = h.project()
	h.logf("合并后窗口=[%s] 新增=%d 行（接缝行只留一份） has_more=%v",
		rowRange(h.view.Window()), added, h.view.HasMore())
	return nil
}

// LoadLatestHistory 回到最新一页：丢掉翻过的历史，窗口回到 tail。
func (h *DriverClient) LoadLatestHistory(ctx context.Context) error {
	h.mu.Lock()
	h.view.ClearOlder()
	h.mu.Unlock()
	return h.refresh(ctx)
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
func (h *DriverClient) SubagentList(ctx context.Context, sessionID string) (contracthub.SubagentListResult, error) {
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

// ListScheduledTasksFor 读定时/周期任务登记表（`schedule.list`）。
//
// 它是 `tui.ScheduledTaskReader`（整张 `port.ScheduledTaskActions`）的线上实现里
// 侧栏「后台异步任务」消费的那一格（M5，2026-11-11）。口径与 `SubagentList` 同一条：
//   - **边缘端口缺失**：如实报一句"未装配"，不当成空列表（空列表 = 没有定时任务，
//     是合法常态；两者在面板上是两种文案）；
//   - **会话名可以留空**：侧栏可能在还没取到快照时被打开，空名按 `enterSession`
//     的同一口径解析，而不是把空串发给板子换回一条 BAD_FRAME；
//   - **不缓存**：每次读都是 `schedule.list` 的全量对账（板上这份快照里就是
//     全局登记表），本地不落第二份事实；
//   - **错误原样交回**："板子不在了"与"没有定时任务"必须画成两种文案。
func (h *DriverClient) ListScheduledTasksFor(ctx context.Context, sessionID string) ([]dto.ScheduledTaskStatus, error) {
	if h.ports.ScheduledTasks == nil {
		return nil, errors.New(
			"boot: 后台任务面板未装配（这块板子/这次装配没有 schedule.list 端口）")
	}
	if strings.TrimSpace(sessionID) == "" {
		resolved, err := h.enterSession(ctx)
		if err != nil {
			h.logf("✗ schedule.list 无法确定会话: %v", err)
			return nil, err
		}
		sessionID = resolved
	}
	h.logf("→ schedule.list session=%s", sessionID)
	tasks, err := h.ports.ScheduledTasks.ListScheduledTasksFor(ctx, sessionID)
	if err != nil {
		h.logf("✗ schedule.list 失败 session=%s: %v", sessionID, err)
		return nil, err
	}
	h.logf("← schedule.list session=%s tasks=%d", sessionID, len(tasks))
	return tasks, nil
}

// ScheduleTaskFor / UpdateScheduledTaskFor / CancelScheduledTaskFor 是整张
// `port.ScheduledTaskActions` 的其余三格（`schedule.edit`）。TUI 本波没有
// 写路径（侧栏是只读面，与 GUI 定时任务弹窗不是同一块 UI），这里只做**原样
// 投影**：会话解析与帧日志口径同 List，业务语义全部留在板上 owner——
// 终端里不新增只对终端生效的任务事实。
func (h *DriverClient) ScheduleTaskFor(ctx context.Context, sessionID string, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error) {
	return h.scheduledTaskWrite(ctx, sessionID, "schedule.create", func(sessionID string) (*dto.ScheduledTaskStatus, error) {
		return h.ports.ScheduledTasks.ScheduleTaskFor(ctx, sessionID, spec)
	})
}

func (h *DriverClient) UpdateScheduledTaskFor(ctx context.Context, sessionID, id string, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error) {
	return h.scheduledTaskWrite(ctx, sessionID, "schedule.update", func(sessionID string) (*dto.ScheduledTaskStatus, error) {
		return h.ports.ScheduledTasks.UpdateScheduledTaskFor(ctx, sessionID, id, spec)
	})
}

func (h *DriverClient) CancelScheduledTaskFor(ctx context.Context, sessionID, id string) error {
	_, err := h.scheduledTaskWrite(ctx, sessionID, "schedule.cancel", func(sessionID string) (*dto.ScheduledTaskStatus, error) {
		return nil, h.ports.ScheduledTasks.CancelScheduledTaskFor(ctx, sessionID, id)
	})
	return err
}

// scheduledTaskWrite 是 schedule.edit 三格共用的投影壳：边缘端口缺失照实报，
// 空会话按 enterSession 解析，帧日志一行一帧。
func (h *DriverClient) scheduledTaskWrite(ctx context.Context, sessionID, method string, call func(string) (*dto.ScheduledTaskStatus, error)) (*dto.ScheduledTaskStatus, error) {
	if h.ports.ScheduledTasks == nil {
		return nil, errors.New(
			"boot: 定时任务写面未装配（这块板子/这次装配没有 schedule.edit 端口）")
	}
	if strings.TrimSpace(sessionID) == "" {
		resolved, err := h.enterSession(ctx)
		if err != nil {
			h.logf("✗ %s 无法确定会话: %v", method, err)
			return nil, err
		}
		sessionID = resolved
	}
	h.logf("→ %s session=%s", method, sessionID)
	task, err := call(sessionID)
	if err != nil {
		h.logf("✗ %s 失败 session=%s: %v", method, sessionID, err)
		return nil, err
	}
	h.logf("← %s session=%s accepted", method, sessionID)
	return task, nil
}

// Submit submits one input through conversation.chat when the owner port is
// wired. That route reaches Application admission, so a second message is
// queued while the current turn is running and title persistence stays in the
// application owner. turn.on is only a compatibility fallback.
func (h *DriverClient) Submit(ctx context.Context, text string) error {
	sessionID, err := h.enterSession(ctx)
	if err != nil {
		return err
	}
	if h.ports.Conversation != nil {
		h.logf("→ conversation.chat session=%s chars=%d", sessionID, len(text))
		receipt, err := h.ports.Conversation.Chat(ctx,
			dto.ConversationSessionRef{Kind: dto.ConversationMain, SessionID: sessionID},
			dto.ConversationChatRequest{Message: text, ClientMsgID: h.nextMsgID("chat")},
		)
		if err != nil {
			h.logf("✗ conversation.chat 失败: %v", err)
			return err
		}
		h.logf("← conversation.chat accepted=%v state=%s timed_out=%v", receipt.Accepted, receipt.State, receipt.TimedOut)
		if !receipt.Accepted {
			return fmt.Errorf("应用层没有受理这条输入（conversation.chat accepted=false）")
		}
		return nil
	}
	if h.ports.Turns == nil {
		return fmt.Errorf("split 形态下没有 conversation.chat / turn.on 提交面（端口缺失）")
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
func (h *DriverClient) Resolve(ctx context.Context, interactionID, optionID string) error {
	h.mu.Lock()
	sessionID := h.view.SessionID()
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
func (h *DriverClient) CancelChat(ctx context.Context, requestID string) (bool, error) {
	h.mu.Lock()
	sessionID := h.view.SessionID()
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

func (h *DriverClient) nextMsgID(prefix string) string {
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
