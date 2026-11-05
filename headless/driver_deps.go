package headless

// driver_deps.go 把一条已握手的板连接折成 headless 的 Dependencies。
//
// 这一层只做两类事：
//  1. 把 driver/port 的线上形状投影成 headless 已有的 RPC 回执形状；
//  2. 持有 headless 自己的视图会话与翻页窗口。
//
// 第 2 件事不能上板：视图会话和翻页窗口都是前端本地状态（board-migration-plan
// §1 #17/#18），因此这里复用 driver/boardview 的唯一缓存规则，不把领域状态塞进
// hub 的 unit。板上真正有 owner 的能力仍由 application/hub/units/* 执行。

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

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/driver/boardview"
	"github.com/RedHuang-0622/seelex/driver/port"
	kernelevent "github.com/RedHuang-0622/seelex/kernel/event"
)

// DriverPortSet 是 headless 从统一驱动面需要的最小端口集合。
//
// 与 GUI 的 DriverPortSet 一样，这里只收今天真的能落到 headless 命令面的格。
// 其余能力由 driver_unwired.go 交出可报错实现，不摆 nil、也不假装空结果成功。
type DriverPortSet struct {
	Catalog        port.Catalog
	Reads          port.Reads
	Lifecycle      port.SessionLifecycle
	Turns          port.Turns
	Answers        port.Answers
	Observations   port.Observations
	Workspace      port.WorkspaceWriteActions
	WorkspaceRead  port.WorkspaceReadActions
	ToolRecords    port.ToolRecordActions
	Switches       port.SwitchActions
	ScheduledTasks port.ScheduledTaskActions
}

// DriverOptions 是端口装配的本地选项。
type DriverOptions struct {
	// DriverID 用于观察者注册与幂等键前缀；空 = headless。
	DriverID string
	// InitialSessionID 是驱动侧当前视图会话的初值。
	InitialSessionID string
	// Report 接收没有 error 通道的降级事实；空 = 丢弃。
	Report func(string)
}

// DriverView 是 headless 前端自己的视图状态。
//
// 板上有会话内容，但没有“headless 现在盯着哪一个会话、翻到了第几页”这两件
// 事实；它们只能由驱动保存。窗口规则全部委托 driver/boardview，避免再长一份。
type DriverView struct {
	driverID   string
	observerID string
	reads      port.Reads
	report     func(string)

	mu   sync.Mutex
	view boardview.Cache
	seq  uint64

	pendingTurn     bool
	pendingSession  string
	pendingRevision uint64
	pendingRequest  string
	pendingSince    time.Time
	pendingMessages int
	pendingLastSeq  uint64
}

// SessionID 读当前视图会话。
func (v *DriverView) SessionID() string {
	if v == nil {
		return ""
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.view.SessionID()
}

// Select 切换视图会话；旧会话的翻页窗口随之作废。
func (v *DriverView) Select(sessionID string) {
	if v == nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.view.Select(sessionID)
}

func (v *DriverView) nextClientMsgID(kind string) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.seq++
	driverID := strings.TrimSpace(v.driverID)
	if driverID == "" {
		driverID = "headless"
	}
	return fmt.Sprintf("%s:%s:%d", driverID, kind, v.seq)
}

func (v *DriverView) note(message string) {
	if v != nil && v.report != nil {
		v.report(message)
	}
}

func (v *DriverView) markTurnSubmitted(sessionID string, revision uint64, requestID string, messages int, lastSeq uint64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.pendingTurn = true
	v.pendingSession = sessionID
	v.pendingRevision = revision
	v.pendingRequest = requestID
	v.pendingSince = time.Now()
	v.pendingMessages = messages
	v.pendingLastSeq = lastSeq
}

func (v *DriverView) pendingTurnSnapshot() (bool, string, uint64, string, time.Time, int, uint64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.pendingTurn, v.pendingSession, v.pendingRevision, v.pendingRequest, v.pendingSince, v.pendingMessages, v.pendingLastSeq
}

func (v *DriverView) clearPendingTurn() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.pendingTurn = false
	v.pendingSession = ""
	v.pendingRevision = 0
	v.pendingRequest = ""
	v.pendingSince = time.Time{}
	v.pendingMessages = 0
	v.pendingLastSeq = 0
}

// DriverDependencies 把统一端口折成 headless 的窄依赖表。
//
// 返回第二项是驱动侧视图状态：headless 的 Resume/BeginNewSession 还要更新它，
// 所以调用方可用返回的 Select/ SessionID 与外层生命周期对齐。
func DriverDependencies(ports DriverPortSet, opts DriverOptions) (Dependencies, *DriverView) {
	driverID := strings.TrimSpace(opts.DriverID)
	if driverID == "" {
		driverID = "headless"
	}
	observerID := driverID
	if suffix, err := newHeadlessSessionID(); err == nil {
		observerID += ":" + suffix
	}
	view := &DriverView{
		driverID: driverID, observerID: observerID,
		reads: ports.Reads, report: opts.Report,
	}
	view.view.Select(opts.InitialSessionID)

	dependencies := Dependencies{
		Events:      &driverEvents{view: view, observations: ports.Observations},
		Snapshot:    &driverSnapshot{view: view},
		Turn:        &driverTurn{view: view, turns: ports.Turns, reads: ports.Reads, activity: sessionActivityOf(ports.Turns)},
		Submission:  &driverSubmission{view: view, turns: ports.Turns, reads: ports.Reads, activity: sessionActivityOf(ports.Turns)},
		Draft:       &driverDraft{view: view, lifecycle: ports.Lifecycle},
		Resume:      &driverResume{view: view, lifecycle: ports.Lifecycle},
		Fork:        unwiredFork{view: view},
		Interaction: &driverInteraction{view: view, answers: ports.Answers},
		History:     &driverHistory{view: view},
		Catalog:     &driverCatalog{view: view, catalog: ports.Catalog},
		Workspace:   unwiredWorkspace{view: view},
		Policy:      unwiredPolicy{view: view},
		Perf:        unwiredPerf{view: view},
		ToolRecords: unwiredToolRecords{view: view},
		Roles:       unwiredRoles{view: view},
		Goal:        unwiredGoal{view: view},
		Subagents:   unwiredSubagents{view: view},
	}
	if ports.Workspace != nil {
		dependencies.Workspace = &driverWorkspace{
			view: view, actions: ports.Workspace, reads: ports.WorkspaceRead, lifecycle: ports.Lifecycle,
		}
	}
	if ports.WorkspaceRead != nil {
		dependencies.WorkspaceRead = &driverWorkspaceRead{
			view: view, actions: ports.WorkspaceRead, writes: ports.Workspace,
		}
	}
	if ports.ToolRecords != nil {
		dependencies.ToolRecords = &driverToolRecords{view: view, actions: ports.ToolRecords}
	}
	if ports.Switches != nil {
		dependencies.Policy = &driverPolicy{view: view, actions: ports.Switches}
	}
	if ports.ScheduledTasks != nil {
		dependencies.Scheduled = &driverScheduledTasks{view: view, actions: ports.ScheduledTasks}
	}
	return dependencies, view
}

func sessionActivityOf(turns port.Turns) port.SessionActivity {
	activity, _ := turns.(port.SessionActivity)
	return activity
}

// ── Snapshot / History：Reads 的统一投影 ─────────────────────────────────

type driverSnapshot struct{ view *DriverView }

var _ ViewSnapshot = (*driverSnapshot)(nil)

func (s *driverSnapshot) Snapshot() (application.Snapshot, error) {
	if s.view == nil || s.view.reads == nil {
		return application.Snapshot{}, errors.New("headless: split 形态下没有 session.snapshot 读面（port.Reads 缺失）")
	}
	view := s.view
	view.mu.Lock()
	defer view.mu.Unlock()
	sessionID := view.view.SessionID()
	if sessionID == "" {
		return application.Snapshot{}, errors.New("headless: 驱动侧还没有视图会话（先 ResumeSession 或 BeginNewSession）")
	}
	snapshot, err := view.reads.Snapshot(context.Background(), sessionID, 0)
	if err != nil {
		return application.Snapshot{}, err
	}
	view.view.ApplySnapshot(snapshot)
	projected := projectHeadlessSnapshot(snapshot, &view.view)
	if projected.Session.ID != "" && projected.Session.ID != view.view.SessionID() {
		view.view.Select(projected.Session.ID)
	}
	return projected, nil
}

type driverHistory struct{ view *DriverView }

var _ HistoryPager = (*driverHistory)(nil)

func (h *driverHistory) LoadMoreHistory(limit int) error {
	if h.view == nil || h.view.reads == nil {
		return errors.New("headless: split 形态下没有 session.history 读面（port.Reads 缺失）")
	}
	view := h.view
	view.mu.Lock()
	defer view.mu.Unlock()
	sessionID := view.view.SessionID()
	if sessionID == "" {
		return errors.New("headless: 驱动侧还没有视图会话，没有可翻的历史")
	}
	page, err := view.reads.History(context.Background(), sessionID, view.view.OlderFirstSeq(), limit)
	if err != nil {
		return err
	}
	view.view.MergePage(page)
	return nil
}

func (h *driverHistory) LoadLatestHistory() error {
	if h.view == nil || h.view.reads == nil {
		return errors.New("headless: split 形态下没有 session.snapshot 读面（port.Reads 缺失）")
	}
	view := h.view
	view.mu.Lock()
	defer view.mu.Unlock()
	sessionID := view.view.SessionID()
	if sessionID == "" {
		return errors.New("headless: 驱动侧还没有视图会话，没有可回的最新窗口")
	}
	view.view.ClearOlder()
	snapshot, err := view.reads.Snapshot(context.Background(), sessionID, 0)
	if err != nil {
		return err
	}
	view.view.ApplySnapshot(snapshot)
	return nil
}

// projectHeadlessSnapshot 是 headless 对板上快照的唯一投影点。
//
// 板上只提供一屏会话内容、会话身份、待批项与窗口位置；运行原件等引擎态字段
// 留零值，不在这里编造。这与会话快照是“有损投影”的既有口径一致。
func projectHeadlessSnapshot(snapshot port.Snapshot, view *boardview.Cache) application.Snapshot {
	projected := application.Snapshot{}
	if len(snapshot.View) > 0 {
		// The sessiond view is authoritative for session identity and rich
		// application projections. In particular, a workspace switch can move
		// the owning session while the read request is still routed through the
		// old sessiond; using only the paged rows would strand the driver on the
		// previous session.
		_ = json.Unmarshal(snapshot.View, &projected)
	}
	rows := view.Window()
	messages := make([]application.Message, 0, len(rows))
	for _, row := range rows {
		messages = append(messages, application.Message{
			ID:        row.ID,
			Role:      row.Role,
			Content:   row.Content,
			EventSeq:  row.Seq,
			CreatedAt: row.At,
		})
	}
	if len(projected.Conversation) > 0 {
		messages = projected.Conversation
	}
	if projected.Session.ID == "" {
		projected.Session = application.SessionState{ID: snapshot.SessionID, Name: snapshot.Title}
	} else if projected.Session.Name == "" {
		projected.Session.Name = snapshot.Title
	}
	if projected.Revision == 0 {
		for _, row := range rows {
			if row.Seq > projected.Revision {
				projected.Revision = row.Seq
			}
		}
		projected.ConversationRevision = projected.Revision
	}
	projected.ProtocolVersion = application.ProtocolVersion
	projected.Conversation = messages
	if projected.Interaction == nil {
		projected.Interaction = projectHeadlessInteraction(snapshot)
	}
	projected.HistoryOffset = len(view.Older())
	projected.TotalMessages = len(rows)
	projected.HasMoreHistory = view.HasMore()
	projected.ConversationWindow = view.WindowSize()
	return projected
}

func projectHeadlessInteraction(snapshot port.Snapshot) *application.Interaction {
	interaction := snapshot.Interaction
	if interaction == nil {
		return nil
	}
	options := make([]application.InteractionOption, 0, len(interaction.Options))
	for _, option := range interaction.Options {
		options = append(options, application.InteractionOption{ID: option.ID, Label: option.Label})
	}
	return &application.Interaction{
		ID:        interaction.ID,
		SessionID: snapshot.SessionID,
		Question:  interaction.Question,
		Risk:      interaction.Risk,
		ToolName:  interaction.ToolName,
		Preview:   interaction.Preview,
		Options:   options,
		Timeout:   interaction.Timeout,
	}
}

// ── Catalog：session.list / session.snapshot ─────────────────────────────

type driverCatalog struct {
	view    *DriverView
	catalog port.Catalog
}

var _ SessionCatalog = (*driverCatalog)(nil)

func (c *driverCatalog) ListSessions() []application.SessionInfo {
	if c.catalog == nil {
		c.view.note("session.list 不可用：split 形态下 port.Catalog 缺失")
		return nil
	}
	summaries, err := c.catalog.ListSessions(context.Background())
	if err != nil {
		c.view.note(fmt.Sprintf("session.list 失败（返回空目录不代表板上没有会话）：%v", err))
		return nil
	}
	sessions := make([]application.SessionInfo, 0, len(summaries))
	for _, summary := range summaries {
		sessions = append(sessions, application.SessionInfo{
			ID:        summary.SessionID,
			Name:      summary.Title,
			UpdatedAt: summary.UpdatedAt,
		})
	}
	return sessions
}

func (c *driverCatalog) SnapshotOf(sessionID string) (application.SessionSnapshot, error) {
	if c.view == nil || c.view.reads == nil {
		return application.SessionSnapshot{}, errors.New("headless: split 形态下没有 session.snapshot 读面（port.Reads 缺失）")
	}
	snapshot, err := c.view.reads.Snapshot(context.Background(), sessionID, 0)
	if err != nil {
		return application.SessionSnapshot{}, err
	}
	var cache boardview.Cache
	cache.Select(sessionID)
	cache.ApplySnapshot(snapshot)
	full := projectHeadlessSnapshot(snapshot, &cache)
	return application.SessionSnapshot{
		ProtocolVersion:      application.ProtocolVersion,
		Revision:             full.Revision,
		ConversationRevision: full.ConversationRevision,
		Session:              full.Session,
		Conversation:         full.Conversation,
		HasMoreHistory:       full.HasMoreHistory,
		ConversationWindow:   full.ConversationWindow,
		TotalMessages:        full.TotalMessages,
	}, nil
}

func (c *driverCatalog) WaitCatalogRefresh(context.Context) error {
	return errors.New("headless: split 形态下没有 WaitCatalogRefresh；session.list 直接读板侧权威索引")
}

// ── 写命令：turn.on / turn.off / interaction.answer / session.* ───────────

type driverSubmission struct {
	view     *DriverView
	turns    port.Turns
	reads    port.Reads
	activity port.SessionActivity
}

var _ Submitter = (*driverSubmission)(nil)

func (s *driverSubmission) Submit(ctx context.Context, text string) error {
	if s.turns == nil {
		return errors.New("headless: split 形态下没有 turn.on 命令面（port.Turns 缺失）")
	}
	sessionID := s.view.SessionID()
	if sessionID == "" {
		return errors.New("headless: 驱动侧还没有视图会话，不知道该把输入发给谁")
	}
	revision := uint64(0)
	requestID := ""
	messageCount := 0
	lastSeq := uint64(0)
	if s.activity != nil {
		if activity, activityErr := s.activity.SessionActivityFor(ctx, sessionID); activityErr == nil {
			lastSeq = activity.LastSeq
		}
	}
	if s.reads != nil {
		if snapshot, readErr := s.reads.Snapshot(ctx, sessionID, 0); readErr == nil && len(snapshot.View) > 0 {
			var projected application.Snapshot
			if json.Unmarshal(snapshot.View, &projected) == nil {
				revision = projected.Revision
				requestID = projected.Chat.RequestID
				messageCount = len(projected.Conversation)
			}
		}
	}
	receipt, err := s.turns.StartTurn(ctx, port.TurnRequest{
		SessionID:   sessionID,
		ClientMsgID: s.view.nextClientMsgID("turn"),
		Text:        text,
	})
	if err != nil {
		return err
	}
	if !receipt.Accepted {
		return errors.New("headless: turn.on 未被受理")
	}
	s.view.markTurnSubmitted(sessionID, revision, requestID, messageCount, lastSeq)
	return nil
}

type driverTurn struct {
	view     *DriverView
	turns    port.Turns
	reads    port.Reads
	activity port.SessionActivity
}

var _ TurnControl = (*driverTurn)(nil)

func (t *driverTurn) CancelChat(requestID string) (bool, error) {
	if t.turns == nil {
		return false, errors.New("headless: split 形态下没有 turn.off 命令面（port.Turns 缺失）")
	}
	sessionID := t.view.SessionID()
	if sessionID == "" {
		return false, errors.New("headless: 驱动侧还没有视图会话，没有可停的回合")
	}
	receipt, err := t.turns.StopTurn(context.Background(), port.StopRequest{
		SessionID:   sessionID,
		ClientMsgID: t.view.nextClientMsgID("stop"),
		TurnID:      requestID,
	})
	if err != nil {
		return false, err
	}
	return receipt.Accepted, nil
}

func (t *driverTurn) WaitForIdle(ctx context.Context) error {
	pending, sessionID, baselineRevision, baselineRequest, pendingSince, baselineMessages, baselineLastSeq := t.view.pendingTurnSnapshot()
	if !pending {
		return nil
	}
	if t.activity != nil {
		ticker := time.NewTicker(50 * time.Millisecond)
		defer ticker.Stop()
		for {
			activity, err := t.activity.SessionActivityFor(ctx, sessionID)
			if err != nil {
				return fmt.Errorf("headless: wait idle activity: %w", err)
			}
			if activity.LastSeq > baselineLastSeq && !activity.TurnActive {
				t.view.clearPendingTurn()
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
			}
		}
	}
	if t.reads == nil {
		return errors.New("headless: split WaitIdle requires session.snapshot")
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	sawRunning := false
	lastRevision := uint64(0)
	stablePolls := 0
	for {
		snapshot, err := t.reads.Snapshot(ctx, sessionID, 0)
		if err != nil {
			return fmt.Errorf("headless: wait idle snapshot: %w", err)
		}
		if len(snapshot.View) == 0 {
			return errors.New("headless: wait idle requires sessiond frontend view")
		}
		var projected application.Snapshot
		if err := json.Unmarshal(snapshot.View, &projected); err != nil {
			return fmt.Errorf("headless: wait idle decode view: %w", err)
		}
		if projected.Chat.Running {
			sawRunning = true
		}
		requestObserved := projected.Chat.RequestID != "" && projected.Chat.RequestID != baselineRequest
		if !projected.Chat.Running && projected.Chat.QueuedCount == 0 &&
			projected.Interaction == nil && projected.Revision > baselineRevision &&
			len(projected.Conversation) > baselineMessages &&
			time.Since(pendingSince) >= 150*time.Millisecond {
			if projected.Revision == lastRevision {
				stablePolls++
			} else {
				lastRevision = projected.Revision
				stablePolls = 0
			}
			if stablePolls >= 2 || sawRunning || requestObserved {
				t.view.clearPendingTurn()
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

type driverInteraction struct {
	view    *DriverView
	answers port.Answers
}

var _ InteractionResolver = (*driverInteraction)(nil)

func (i *driverInteraction) Resolve(ctx context.Context, interactionID, optionID string) error {
	if i.answers == nil {
		return errors.New("headless: split 形态下没有 interaction.answer 命令面（port.Answers 缺失）")
	}
	sessionID := i.view.SessionID()
	if sessionID == "" {
		return errors.New("headless: 驱动侧还没有视图会话，不知道待批项属于谁")
	}
	receipt, err := i.answers.AnswerInteraction(ctx, port.AnswerRequest{
		SessionID:     sessionID,
		InteractionID: interactionID,
		OptionID:      optionID,
		ClientMsgID:   i.view.nextClientMsgID("answer"),
	})
	if err != nil {
		return err
	}
	if !receipt.Accepted {
		return errors.New("headless: interaction.answer 未被受理")
	}
	return nil
}

type driverResume struct {
	view      *DriverView
	lifecycle port.SessionLifecycle
}

var _ SessionResumer = (*driverResume)(nil)

func (r *driverResume) Resume(sessionID string) error {
	if r.lifecycle == nil {
		return errors.New("headless: split 形态下没有 session.resume 命令面（port.SessionLifecycle 缺失）")
	}
	if _, err := r.lifecycle.ResumeSession(context.Background(), sessionID); err != nil {
		return err
	}
	r.view.Select(sessionID)
	return nil
}

type driverDraft struct {
	view      *DriverView
	lifecycle port.SessionLifecycle
}

var _ DraftStarter = (*driverDraft)(nil)

func (d *driverDraft) Begin() error {
	if d.lifecycle == nil {
		return errors.New("headless: split 形态下没有 session.create 命令面（port.SessionLifecycle 缺失）")
	}
	sessionID, err := newHeadlessSessionID()
	if err != nil {
		return err
	}
	receipt, err := d.lifecycle.CreateSession(context.Background(), port.CreateSessionRequest{
		SessionID: sessionID,
		Title:     "Headless session",
	})
	if err != nil {
		return err
	}
	if !receipt.Created {
		return fmt.Errorf("headless: session.create 未创建新会话 %s", sessionID)
	}
	// Split workspace writes are routed to a sessiond. A created record alone has
	// no host, so an immediate "create workspace -> bind draft" flow would fail
	// before the first turn. Wake this empty session now; it remains a draft in
	// the Application until the first Submit materializes it.
	if _, err := d.lifecycle.ResumeSession(context.Background(), sessionID); err != nil {
		return fmt.Errorf("headless: wake new session %s: %w", sessionID, err)
	}
	d.view.Select(sessionID)
	return nil
}

func newHeadlessSessionID() (string, error) {
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("headless: 生成会话 ID 失败: %w", err)
	}
	return "headless-" + hex.EncodeToString(buf[:]), nil
}

// ── Events：observer.register 推送 → headless SSE ────────────────────────

// EventSubscription 是 headless 控制面拥有的订阅句柄。
type EventSubscription struct {
	Events <-chan application.Event
	close  func()
}

// Close 关闭订阅；可重复调用。
func (s EventSubscription) Close() {
	if s.close != nil {
		s.close()
	}
}

type contextualEvents interface {
	SubscribeContext(ctx context.Context, buffer int) (EventSubscription, error)
}

type driverEvents struct {
	view         *DriverView
	observations port.Observations
}

var _ ViewEvents = (*driverEvents)(nil)

func (e *driverEvents) Subscribe(buffer int) application.Subscription {
	subscription, err := e.SubscribeContext(context.Background(), buffer)
	if err != nil {
		hub := kernelevent.NewEventHub()
		failed := hub.Subscribe(1)
		hub.Publish(application.EventError, 0, "", map[string]string{"error": err.Error()})
		return failed
	}
	// 兼容旧接口不可构造带 Close 的 application.Subscription；控制面会优先走
	// contextualEvents，因此这里只用于旧调用方，返回的通道由来源上下文决定。
	return application.Subscription{Events: subscription.Events}
}

func (e *driverEvents) SubscribeContext(ctx context.Context, buffer int) (EventSubscription, error) {
	if e.observations == nil {
		return EventSubscription{}, errors.New("headless: split 形态下没有 observer.register 推送面（port.Observations 缺失）")
	}
	if buffer < 1 {
		buffer = 1
	}
	driverID := "headless"
	if e.view != nil && strings.TrimSpace(e.view.driverID) != "" {
		driverID = e.view.driverID
	}
	observerID := driverID
	if e.view != nil && strings.TrimSpace(e.view.observerID) != "" {
		observerID = e.view.observerID
	}
	var sessionIDs []string
	if e.view != nil {
		if sessionID := strings.TrimSpace(e.view.SessionID()); sessionID != "" {
			sessionIDs = []string{sessionID}
		}
	}
	runCtx, cancel := context.WithCancel(ctx)
	pushes, err := e.observations.Observe(runCtx, port.ObservationOptions{
		ObserverID: observerID,
		DriverID:   driverID,
		Kind:       "headless",
		SessionIDs: sessionIDs,
		QueueCap:   buffer,
	})
	if err != nil {
		cancel()
		return EventSubscription{}, err
	}
	events := make(chan application.Event, buffer)
	go func() {
		defer close(events)
		var delivery uint64
		for {
			select {
			case <-runCtx.Done():
				return
			case push, ok := <-pushes:
				if !ok {
					return
				}
				if boardview.IsGapPush(push) {
					delivery++
					event := application.Event{
						ProtocolVersion: application.ProtocolVersion,
						DeliverySeq:     delivery,
						Kind:            application.EventResyncRequired,
					}
					select {
					case events <- event:
					case <-runCtx.Done():
						return
					}
					continue
				}
				if push.Method != port.PushEvent {
					continue
				}
				event, ok := headlessEventOfPush(push)
				if !ok {
					continue
				}
				delivery++
				event.DeliverySeq = delivery
				select {
				case events <- event:
				case <-runCtx.Done():
					return
				}
			}
		}
	}()
	var once sync.Once
	return EventSubscription{
		Events: events,
		close: func() {
			once.Do(func() {
				cancel()
				if releaser, ok := e.observations.(interface {
					Unobserve(context.Context) error
				}); ok {
					_ = releaser.Unobserve(context.Background())
				}
			})
		},
	}, nil
}

func headlessEventOfPush(push port.Push) (application.Event, bool) {
	projected, ok := boardview.EventOfPush(push)
	if !ok {
		return application.Event{}, false
	}
	return application.Event{
		ProtocolVersion: application.ProtocolVersion,
		Seq:             projected.Seq,
		DeliverySeq:     projected.DeliverySeq,
		SessionID:       projected.SessionID,
		Kind:            application.EventKind(projected.Kind),
		Payload:         projected.Payload,
	}, true
}
