package gui

// driver_deps_test.go —— split 形态 GUI 装配器的**进程内**判据（不起板、不开窗口）。
//
// 真进程级的判据在 `gui/driver_deps_live_test.go`（真 hub + 真 sessiond，`package gui_test`）。
// 本文件钉的是三件在假端口上就能说清的事：
//
//  1. **接上的格真的把端口用起来**（提交发到 `turn.on`、列表折出目录、快照带会话身份）；
//  2. **没接的格每一格都回得出"缺哪个端口 / 对应板上哪条 RPC"**（`*UnwiredError`），
//     而不是空列表或零值；
//  3. 没有 error 通道的那六格不静默（`noteUnwiredOnce` 记录了原因）。

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// —— 假端口：只声明自己那一格的方法，签名一旦漂开就编译失败 ——

type stubReads struct {
	snapshot    port.Snapshot
	snapshotErr error
	history     port.HistoryPage
	// limit 与 sessionID 记下来：判据要证明"驱动问的是哪个会话、用没用板子的窗口口径"。
	snapshotSession string
	snapshotLimit   int
	historyBefore   uint64
}

func (s *stubReads) Snapshot(_ context.Context, sessionID string, limit int) (port.Snapshot, error) {
	s.snapshotSession = sessionID
	s.snapshotLimit = limit
	return s.snapshot, s.snapshotErr
}

func (s *stubReads) History(_ context.Context, sessionID string, beforeSeq uint64, limit int) (port.HistoryPage, error) {
	s.historyBefore = beforeSeq
	page := s.history
	page.SessionID = sessionID
	return page, nil
}

type stubCatalog struct {
	summaries []port.SessionSummary
	err       error
}

func (s *stubCatalog) ListSessions(context.Context) ([]port.SessionSummary, error) {
	return s.summaries, s.err
}

type stubTurns struct {
	started   []port.TurnRequest
	stopped   []port.StopRequest
	accepted  bool
	startErr  error
	stopErr   error
	stopReply bool
}

func (s *stubTurns) StartTurn(_ context.Context, request port.TurnRequest) (port.TurnReceipt, error) {
	s.started = append(s.started, request)
	return port.TurnReceipt{Accepted: s.accepted}, s.startErr
}

func (s *stubTurns) StopTurn(_ context.Context, request port.StopRequest) (port.StopReceipt, error) {
	s.stopped = append(s.stopped, request)
	return port.StopReceipt{Accepted: s.stopReply}, s.stopErr
}

type stubAnswers struct{ requests []port.AnswerRequest }

func (s *stubAnswers) AnswerInteraction(_ context.Context, request port.AnswerRequest) (port.AnswerReceipt, error) {
	s.requests = append(s.requests, request)
	return port.AnswerReceipt{Accepted: true, InteractionID: request.InteractionID}, nil
}

type stubObservations struct {
	options []port.ObservationOptions
}

func (s *stubObservations) Observe(_ context.Context, options port.ObservationOptions) (<-chan port.Push, error) {
	s.options = append(s.options, options)
	return make(chan port.Push), nil
}

func (s *stubObservations) Ack(context.Context, map[string]uint64) error { return nil }

type stubLifecycle struct {
	created   []port.CreateSessionRequest
	calls     []string
	resumed   []string
	pinned    []bool
	createErr error
	resumeErr error
}

func (s *stubLifecycle) CreateSession(_ context.Context, request port.CreateSessionRequest) (port.CreateSessionReceipt, error) {
	s.created = append(s.created, request)
	s.calls = append(s.calls, "create:"+request.SessionID)
	return port.CreateSessionReceipt{Created: true}, s.createErr
}

func (s *stubLifecycle) ResumeSession(_ context.Context, sessionID string) (port.ResumeSessionReceipt, error) {
	s.resumed = append(s.resumed, sessionID)
	s.calls = append(s.calls, "resume:"+sessionID)
	return port.ResumeSessionReceipt{SessionID: sessionID, State: "active"}, s.resumeErr
}

func (s *stubLifecycle) EvictSession(context.Context, string) (port.EvictSessionReceipt, error) {
	return port.EvictSessionReceipt{}, nil
}

func (s *stubLifecycle) SetSessionPinned(_ context.Context, sessionID string, pinned bool) (port.PinReceipt, error) {
	s.pinned = append(s.pinned, pinned)
	return port.PinReceipt{Pinned: pinned}, nil
}

// testDependencies 把装配器接在一组假端口上（每格真调一次就会留下痕迹）。
func testDependencies(t *testing.T, reads *stubReads, catalog *stubCatalog, turns *stubTurns,
	answers *stubAnswers, lifecycle *stubLifecycle, initialSession string) Dependencies {
	t.Helper()
	reports := &reportRecorder{}
	deps, view := DriverDependencies(DriverPortSet{
		Catalog:   catalog,
		Reads:     reads,
		Lifecycle: lifecycle,
		Turns:     turns,
		Answers:   answers,
	}, DriverOptions{DriverID: "seelex-gui", InitialSessionID: initialSession, Report: reports.record})
	if view == nil {
		t.Fatalf("DriverDependencies 没有交出驱动侧视图状态（视图会话是前端本地状态，必须由它持有）")
	}
	return deps
}

func testDependenciesWithObservations(t *testing.T, observations port.Observations, driverID string) Dependencies {
	t.Helper()
	deps, view := DriverDependencies(DriverPortSet{
		Reads:        &stubReads{},
		Lifecycle:    &stubLifecycle{},
		Catalog:      &stubCatalog{},
		Turns:        &stubTurns{},
		Answers:      &stubAnswers{},
		Observations: observations,
	}, DriverOptions{DriverID: driverID})
	if view == nil {
		t.Fatalf("DriverDependencies 没有交出驱动侧视图状态")
	}
	return deps
}

type reportRecorder struct{ messages []string }

func (r *reportRecorder) record(message string) { r.messages = append(r.messages, message) }

// ── 1) 接上的格：端口真被用起来 ─────────────────────────────────────────────

func TestDriverDependenciesWiresCatalogAndSnapshot(t *testing.T) {
	reads := &stubReads{snapshot: port.Snapshot{
		SessionID: "sess-1",
		Title:     "板上会话",
		State:     "active",
		Rows: []port.Row{
			{Seq: 1, ID: "msg-1", Role: "user", Content: "你好"},
			{Seq: 2, ID: "msg-2", Role: "assistant", Content: "在的"},
		},
		Window: port.Window{Limit: 200, WindowSize: 200, HasMore: true, NextBeforeSeq: 2},
	}}
	catalog := &stubCatalog{summaries: []port.SessionSummary{
		{SessionID: "sess-1", Title: "板上会话", State: "active"},
		{SessionID: "sess-2", Title: "另一条"},
	}}
	deps := testDependencies(t, reads, catalog, &stubTurns{}, &stubAnswers{}, &stubLifecycle{}, "sess-1")
	ctx := context.Background()

	sessions := deps.SessionCatalog.ListSessions(ctx)
	if len(sessions) != 2 || sessions[0].ID != "sess-1" || sessions[0].Name != "板上会话" {
		t.Fatalf("session.list 没折成目录行：%+v", sessions)
	}

	snapshot, err := deps.ViewSnapshot.Snapshot(ctx)
	if err != nil {
		t.Fatalf("ViewSnapshot.Snapshot: %v", err)
	}
	if reads.snapshotSession != "sess-1" {
		t.Fatalf("快照问的是 %q，期望视图会话 sess-1", reads.snapshotSession)
	}
	if snapshot.Session.ID != "sess-1" || snapshot.Session.Name != "板上会话" {
		t.Fatalf("投影丢了会话身份：%+v", snapshot.Session)
	}
	if len(snapshot.Conversation) != 2 || snapshot.Conversation[1].Content != "在的" {
		t.Fatalf("投影丢了对话行：%+v", snapshot.Conversation)
	}
	if !snapshot.HasMoreHistory || snapshot.ConversationWindow != 200 {
		t.Fatalf("窗口事实没进投影：has_more=%v window=%d", snapshot.HasMoreHistory, snapshot.ConversationWindow)
	}
	// 引擎原件不编造：板上这一屏没有它们，投影必须留零值。
	if snapshot.Runtime.Model != "" || snapshot.Chat.Running {
		t.Fatalf("投影编造了板上没有的事实：runtime=%+v chat=%+v", snapshot.Runtime, snapshot.Chat)
	}
}

func TestDriverSnapshotWithoutViewSessionIsAnError(t *testing.T) {
	reads := &stubReads{snapshot: port.Snapshot{SessionID: "sess-1"}}
	deps := testDependencies(t, reads, &stubCatalog{}, &stubTurns{}, &stubAnswers{}, &stubLifecycle{}, "")

	snapshot, err := deps.ViewSnapshot.Snapshot(context.Background())
	if err == nil {
		t.Fatalf("没有视图会话却返回了快照（%+v）：空快照会让界面显示\"这个会话什么都没有\"", snapshot)
	}
	if !strings.Contains(err.Error(), "视图会话") {
		t.Fatalf("错误文案没说清缺什么：%v", err)
	}
	if reads.snapshotSession != "" {
		t.Fatalf("没有视图会话时不该向板子发读请求（发了用的是什么会话？）")
	}
}

func TestDriverDependenciesSubmitGoesToTurnOn(t *testing.T) {
	turns := &stubTurns{accepted: true}
	deps := testDependencies(t, &stubReads{}, &stubCatalog{}, turns, &stubAnswers{}, &stubLifecycle{}, "sess-1")
	ctx := context.Background()

	if err := deps.SessionSubmit.SubmitToSession(ctx, "sess-1", "你好"); err != nil {
		t.Fatalf("SubmitToSession: %v", err)
	}
	if err := deps.Submission.Submit(ctx, "再来一句"); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if len(turns.started) != 2 {
		t.Fatalf("turn.on 发了 %d 次，期望 2 次", len(turns.started))
	}
	if turns.started[0].SessionID != "sess-1" || turns.started[0].Text != "你好" {
		t.Fatalf("第一句没有落到 turn.on 的入参里：%+v", turns.started[0])
	}
	// 视图会话的提交也要带对 session_id（不然会发到别人那儿）。
	if turns.started[1].SessionID != "sess-1" || turns.started[1].Text != "再来一句" {
		t.Fatalf("视图会话提交没有带对 session_id：%+v", turns.started[1])
	}
	for i, request := range turns.started {
		if strings.TrimSpace(request.ClientMsgID) == "" {
			t.Fatalf("第 %d 次 turn.on 没有幂等键（client_msg_id）：重试会真的跑第二回合", i+1)
		}
	}
	if turns.started[0].ClientMsgID == turns.started[1].ClientMsgID {
		t.Fatalf("两次提交用了同一个幂等键：板子会把第二句当成重试丢掉")
	}
}

func TestDriverDependenciesSubmitRefusesToDropImages(t *testing.T) {
	turns := &stubTurns{accepted: true}
	deps := testDependencies(t, &stubReads{}, &stubCatalog{}, turns, &stubAnswers{}, &stubLifecycle{}, "sess-1")

	err := deps.SessionSubmit.SubmitToSessionWithImages(context.Background(), "sess-1", "看图",
		[]dto.ComposerImage{{Ref: "img-1"}})
	assertUnwired(t, err, "media.attach")
	if len(turns.started) != 0 {
		t.Fatalf("带图提交被发到了 turn.on：图片会静默丢掉，模型看不见图而用户以为看见了")
	}
}

func TestDriverDependenciesInterviewAndTurnOffUsePorts(t *testing.T) {
	answers := &stubAnswers{}
	turns := &stubTurns{stopReply: true}
	lifecycle := &stubLifecycle{}
	deps := testDependencies(t, &stubReads{}, &stubCatalog{}, turns, answers, lifecycle, "sess-1")
	ctx := context.Background()

	if err := deps.Interaction.Resolve(ctx, "int-1", "allow"); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(answers.requests) != 1 || answers.requests[0].SessionID != "sess-1" ||
		answers.requests[0].InteractionID != "int-1" || answers.requests[0].OptionID != "allow" {
		t.Fatalf("interaction.answer 的入参不对：%+v", answers.requests)
	}
	if answers.requests[0].ClientMsgID == "" {
		t.Fatalf("interaction.answer 没有幂等键")
	}

	stopped, err := deps.Turn.CancelChat(ctx, "turn-7")
	if err != nil || !stopped {
		t.Fatalf("CancelChat = (%v,%v)，期望受理", stopped, err)
	}
	if len(turns.stopped) != 1 || turns.stopped[0].SessionID != "sess-1" || turns.stopped[0].TurnID != "turn-7" {
		t.Fatalf("turn.off 的入参不对：%+v", turns.stopped)
	}

	if err := deps.Resume.Resume(ctx, "sess-9"); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if len(lifecycle.resumed) != 1 || lifecycle.resumed[0] != "sess-9" {
		t.Fatalf("session.resume 没发出去：%+v", lifecycle.resumed)
	}
}

func TestDriverObservationsCarryGUIIdentity(t *testing.T) {
	observations := &stubObservations{}
	deps := testDependenciesWithObservations(t, observations, "seelex-gui")

	if _, err := deps.Observations.Observe(context.Background(), port.ObservationOptions{
		Kind: "gui", QueueCap: 64, SessionIDs: []string{"sess-1"},
	}); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if len(observations.options) != 1 {
		t.Fatalf("observer.register 没发出去：%+v", observations.options)
	}
	got := observations.options[0]
	if got.ObserverID != "seelex-gui" || got.DriverID != "seelex-gui" {
		t.Fatalf("observer.register 身份 = observer:%q driver:%q，期望都带 seelex-gui；空身份会被 hubclient 拒绝，GUI 只能停在旧快照", got.ObserverID, got.DriverID)
	}
	if got.Kind != "gui" || got.QueueCap != 64 || len(got.SessionIDs) != 1 || got.SessionIDs[0] != "sess-1" {
		t.Fatalf("observer.register 其它字段被改坏：%+v", got)
	}
}

func TestDriverResumeSwitchesViewSession(t *testing.T) {
	reads := &stubReads{snapshot: port.Snapshot{SessionID: "sess-9"}}
	lifecycle := &stubLifecycle{}
	deps, view := DriverDependencies(DriverPortSet{
		Reads: reads, Lifecycle: lifecycle, Catalog: &stubCatalog{}, Turns: &stubTurns{}, Answers: &stubAnswers{},
	}, DriverOptions{InitialSessionID: "sess-1"})

	if view.SessionID() != "sess-1" {
		t.Fatalf("初值不是 sess-1：%q", view.SessionID())
	}
	if err := deps.Resume.Resume(context.Background(), "sess-9"); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if view.SessionID() != "sess-9" {
		t.Fatalf("唤醒成功后视图会话还是 %q：界面会停在旧会话上，看起来\"做成了\"", view.SessionID())
	}
	if _, err := deps.ViewSnapshot.Snapshot(context.Background()); err != nil {
		t.Fatalf("切过视图后快照失败：%v", err)
	}
	if reads.snapshotSession != "sess-9" {
		t.Fatalf("快照问的是 %q，期望切过去之后的 sess-9", reads.snapshotSession)
	}
}

func TestDriverDraftBeginCreatesAndResumesHost(t *testing.T) {
	lifecycle := &stubLifecycle{}
	deps, view := DriverDependencies(DriverPortSet{
		Reads: &stubReads{}, Lifecycle: lifecycle, Catalog: &stubCatalog{}, Turns: &stubTurns{}, Answers: &stubAnswers{},
	}, DriverOptions{InitialSessionID: "sess-old"})

	if err := deps.Draft.Begin(context.Background()); err != nil {
		t.Fatalf("Draft.Begin: %v", err)
	}
	if len(lifecycle.created) != 1 || len(lifecycle.resumed) != 1 {
		t.Fatalf("新草稿必须 create + resume 各一次，实际 created=%+v resumed=%v", lifecycle.created, lifecycle.resumed)
	}
	sessionID := lifecycle.created[0].SessionID
	if sessionID == "" || lifecycle.created[0].State != "dormant" {
		t.Fatalf("session.create 入参不对：%+v", lifecycle.created[0])
	}
	if got, want := lifecycle.calls, []string{"create:" + sessionID, "resume:" + sessionID}; len(got) != 2 ||
		got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("新草稿调用顺序 = %v，期望 %v；只 create 会留下没有宿主可读快照的 dormant 会话", got, want)
	}
	if view.SessionID() != sessionID {
		t.Fatalf("resume 成功后视图会话 = %q，期望 %q", view.SessionID(), sessionID)
	}
}

func TestDriverDraftBeginKeepsViewWhenResumeFails(t *testing.T) {
	resumeErr := errors.New("sessiond 启动失败")
	lifecycle := &stubLifecycle{resumeErr: resumeErr}
	deps, view := DriverDependencies(DriverPortSet{
		Reads: &stubReads{}, Lifecycle: lifecycle, Catalog: &stubCatalog{}, Turns: &stubTurns{}, Answers: &stubAnswers{},
	}, DriverOptions{InitialSessionID: "sess-old"})

	err := deps.Draft.Begin(context.Background())
	if !errors.Is(err, resumeErr) {
		t.Fatalf("Draft.Begin 错误 = %v，期望透传 resume 错误", err)
	}
	if view.SessionID() != "sess-old" {
		t.Fatalf("resume 失败后视图切到了 %q，期望保留 sess-old；否则界面会显示一个无宿主会话", view.SessionID())
	}
}

func TestBridgeNewSessionCanSubmitImmediately(t *testing.T) {
	turns := &stubTurns{accepted: true}
	lifecycle := &stubLifecycle{}
	deps, view := DriverDependencies(DriverPortSet{
		Reads: &stubReads{}, Lifecycle: lifecycle, Catalog: &stubCatalog{}, Turns: turns,
		Answers: &stubAnswers{}, Observations: &stubObservations{},
	}, DriverOptions{DriverID: "seelex-gui"})
	bridge, err := NewBridge(deps, Options{})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}

	if err := bridge.BeginNewSession(); err != nil {
		t.Fatalf("BeginNewSession: %v", err)
	}
	if err := bridge.Submit("新会话里的第一句"); err != nil {
		t.Fatalf("新会话没有选中就无法立即发送：%v", err)
	}
	if len(lifecycle.created) != 1 || len(turns.started) != 1 {
		t.Fatalf("调用次数不对：created=%+v started=%+v", lifecycle.created, turns.started)
	}
	if want := lifecycle.created[0].SessionID; view.SessionID() != want ||
		turns.started[0].SessionID != want {
		t.Fatalf("新建后视图/提交会话不一致：view=%q submit=%q want=%q",
			view.SessionID(), turns.started[0].SessionID, want)
	}
}

func TestDriverHistoryPaginationDedupesSeam(t *testing.T) {
	reads := &stubReads{
		snapshot: port.Snapshot{SessionID: "sess-1", Rows: []port.Row{
			{Seq: 3, ID: "msg-3", Role: "user", Content: "第三行"},
			{Seq: 4, ID: "msg-4", Role: "assistant", Content: "第四行"},
		}, Window: port.Window{HasMore: true, WindowSize: 2}},
		history: port.HistoryPage{Rows: []port.Row{
			{Seq: 1, ID: "msg-1", Role: "user", Content: "第一行"},
			{Seq: 2, ID: "msg-2", Role: "assistant", Content: "第二行"},
			// 接缝行：页末行 = 上一页首行（协议保证相邻页重叠 ≥1 行）。
			{Seq: 3, ID: "msg-3", Role: "user", Content: "第三行"},
		}},
	}
	deps := testDependencies(t, reads, &stubCatalog{}, &stubTurns{}, &stubAnswers{}, &stubLifecycle{}, "sess-1")
	ctx := context.Background()

	if err := deps.History.LoadMoreHistory(ctx, 3); err != nil {
		t.Fatalf("LoadMoreHistory: %v", err)
	}
	if reads.historyBefore != 0 {
		t.Fatalf("第一次翻页的 before_seq 是 %d：还没读过快照时应该是 0（读最新一页）", reads.historyBefore)
	}
	snapshot, err := deps.ViewSnapshot.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	var seqs []uint64
	for _, message := range snapshot.Conversation {
		seqs = append(seqs, message.EventSeq)
	}
	// 期望 1,2,3,4：接缝行只留一份，且拼在最新窗口前面。
	if len(seqs) != 4 || seqs[0] != 1 || seqs[1] != 2 || seqs[2] != 3 || seqs[3] != 4 {
		t.Fatalf("翻页后的窗口 seq = %v，期望 [1 2 3 4]（接缝行去重）", seqs)
	}
	if snapshot.HistoryOffset != 2 {
		t.Fatalf("HistoryOffset = %d，期望 2（拼进来两行更早的）", snapshot.HistoryOffset)
	}

	// 快照刷新不能抹掉已经翻出来的旧页（否则界面上表现为"翻不动"）。
	if _, err := deps.ViewSnapshot.Snapshot(ctx); err != nil {
		t.Fatalf("第二次 Snapshot: %v", err)
	}
	if err := deps.History.LoadLatestHistory(ctx); err != nil {
		t.Fatalf("LoadLatestHistory: %v", err)
	}
	snapshot, err = deps.ViewSnapshot.Snapshot(ctx)
	if err != nil {
		t.Fatalf("回到最新后的 Snapshot: %v", err)
	}
	if len(snapshot.Conversation) != 2 || snapshot.Conversation[0].EventSeq != 3 {
		t.Fatalf("回最新一页后还剩 %d 行（首行 seq=%d），期望只有 3,4",
			len(snapshot.Conversation), snapshot.Conversation[0].EventSeq)
	}
}

func TestDriverMetaOnlyPinnedIsWired(t *testing.T) {
	lifecycle := &stubLifecycle{}
	deps := testDependencies(t, &stubReads{}, &stubCatalog{}, &stubTurns{}, &stubAnswers{}, lifecycle, "sess-1")
	ctx := context.Background()

	if err := deps.Meta.SetSessionMeta(ctx, "sess-1", protocol.SessionMeta{Pinned: true}); err != nil {
		t.Fatalf("置顶是唯一接得上的位，却失败了：%v", err)
	}
	if len(lifecycle.pinned) != 1 || !lifecycle.pinned[0] {
		t.Fatalf("session.pin 没发出去：%+v", lifecycle.pinned)
	}
	err := deps.Meta.SetSessionMeta(ctx, "sess-1", protocol.SessionMeta{Pinned: true, Alias: "别名"})
	assertUnwired(t, err, "session.meta")
	if len(lifecycle.pinned) != 1 {
		t.Fatalf("别名落地失败时不该悄悄只写置顶（用户会以为别名保存了）")
	}
}

// ── 2) 未接的格：每一格都要说出缺什么 ─────────────────────────────────────

// TestDriverDependenciesUnwiredGridsNameThePortAndRPC 是本轮最重要的一条：
// 逐格调用未接线的方法，断言错误里**同时**有"端口"与"板上哪条 RPC"。
func TestDriverDependenciesUnwiredGridsNameThePortAndRPC(t *testing.T) {
	deps := testDependencies(t, &stubReads{}, &stubCatalog{}, &stubTurns{}, &stubAnswers{},
		&stubLifecycle{}, "sess-1")
	ctx := context.Background()

	cases := []struct {
		grid   string
		port   string
		rpc    string
		invoke func() error
	}{
		{"Accounts", "port.Accounts", "account.*", func() error {
			_, err := deps.Accounts.AccountDetails(ctx, "main")
			return err
		}},
		{"Switches", "port.Switches", "policy.", func() error {
			_, err := deps.Switches.SetPermissionTier(ctx, "manual")
			return err
		}},
		{"Goals", "port.Goals", "goal.pause", func() error { return deps.Goals.GoalPause(ctx) }},
		{"RoleSettings", "port.RoleSettings", "policy.read", func() error {
			_, _, err := deps.RoleSettings.RoleAccount(ctx, "sess-1", "tl")
			return err
		}},
		{"Completion", "port.Completion", "本机输入补全", func() error {
			_, err := deps.Completion.Suggestions(ctx, "")
			return err
		}},
		{"Perf", "port.PerfReader", "本机进程指标", func() error {
			_, err := deps.Perf.PerfStats(ctx)
			return err
		}},
		{"MessageEdit", "port.MessageEdit", "session.edit_and_fork", func() error {
			_, err := deps.MessageEdit.EditUserMessageAndFork(ctx, "sess-1", protocol.EditUserMessageForkRequest{})
			return err
		}},
		{"Queue", "port.Queue", "queue.reorder", func() error {
			return deps.Queue.ReorderQueuedInput(ctx, "sess-1", 0, 1)
		}},
		{"Conversation", "port.ConversationSessions", "conversation.view", func() error {
			_, err := deps.Conversation.View(ctx, dto.ConversationSessionRef{}, dto.ConversationViewRequest{})
			return err
		}},
		{"HistorySearch", "port.HistorySearch", "history.search", func() error {
			_, err := deps.HistorySearch.SearchHistory(ctx, "x", 10)
			return err
		}},
		{"References", "port.References", "reference.tool_result", func() error {
			_, err := deps.References.ToolResultContent(ctx, "ref", 0, 10)
			return err
		}},
		{"WorkspaceCatalog", "port.WorkspaceCatalog", "workspace.read", func() error {
			_, err := deps.WorkspaceCatalog.WorkspaceGitRepos(ctx)
			return err
		}},
		{"WorkspaceActions", "port.WorkspaceActions", "workspace.write", func() error {
			_, err := deps.WorkspaceActions.Tree(ctx, "", 2)
			return err
		}},
		{"Composer", "port.ComposerMedia", "media.attach", func() error {
			_, err := deps.Composer.AttachUserImage(ctx, dto.ComposerImageRequest{})
			return err
		}},
		{"Schedules", "port.ScheduledTasks", "schedule.list", func() error {
			_, err := deps.Schedules.ScheduleTask(ctx, dto.ScheduledTaskSpec{})
			return err
		}},
		{"WorkItems", "port.WorkItems", "work_item.", func() error {
			return deps.WorkItems.UpdateWorkItemStatus(ctx, "item-1", "done")
		}},
		{"Subagents", "port.SubagentInspector", "execution.subagent_list", func() error {
			_, err := deps.Subagents.Detail(ctx, "node-1")
			return err
		}},
		{"RoleSessions", "port.RoleSessionReader", "role_session.read", func() error {
			_, err := deps.RoleSessions.RoleSnapshot(ctx, "sess-1", "tl", "role-sess")
			return err
		}},
		{"ToolRecords", "port.ToolRecords", "tool_record.board", func() error {
			_, err := deps.ToolRecords.SetEnabled(ctx, true)
			return err
		}},
		{"SessionSSH", "port.SessionSSH", "ssh.user_spaces", func() error {
			_, err := deps.SessionSSH.State(ctx, "sess-1")
			return err
		}},
		{"Fork", "port.SessionForker", "session.fork", func() error {
			_, err := deps.Fork.ForkLatest(ctx, "sess-1")
			return err
		}},
		{"Delete", "port.SessionDeleter", "session.delete", func() error { return deps.Delete.Delete(ctx, "sess-1") }},
		{"Archive", "port.SessionArchiver", "session.archive", func() error {
			return deps.Archive.Archive(ctx, "sess-1")
		}},
		{"SessionCatalog.GetSessionTranscript", "port.SessionCatalog", "session.history", func() error {
			_, err := deps.SessionCatalog.GetSessionTranscript(ctx, "sess-1", 1, 2)
			return err
		}},
		{"SessionCatalog.SessionInputIndex", "port.SessionCatalog", "session.input_index", func() error {
			_, err := deps.SessionCatalog.SessionInputIndex(ctx, "sess-1")
			return err
		}},
		{"SessionCatalog.WaitCatalogRefresh", "port.SessionCatalog", "session.list", func() error {
			return deps.SessionCatalog.WaitCatalogRefresh(ctx)
		}},
	}
	for _, testcase := range cases {
		t.Run(testcase.grid, func(t *testing.T) {
			err := testcase.invoke()
			if err == nil {
				t.Fatalf("%s 返回了 nil：这一格在 split 形态下没有来源，nil 会被当成\"成功了\"", testcase.grid)
			}
			var unwired *UnwiredError
			if !errors.As(err, &unwired) {
				t.Fatalf("%s 的错误不是 *UnwiredError（调用方没法区分\"没搬过来\"与\"这次失败\"）：%v", testcase.grid, err)
			}
			message := err.Error()
			for _, want := range []string{testcase.port, testcase.rpc} {
				if !strings.Contains(message, want) {
					t.Fatalf("%s 的文案没说清缺什么：要含 %q，实际 %q", testcase.grid, want, message)
				}
			}
		})
	}
}

// TestDriverDependenciesUnwiredZeroValueGridsAreNotSilent 钉住那六格"没有 error 通道"
// 的读法：它们只能回零值，但**不许静默**——原因必须被记下来（一次一格）。
func TestDriverDependenciesUnwiredZeroValueGridsAreNotSilent(t *testing.T) {
	deps := testDependencies(t, &stubReads{}, &stubCatalog{}, &stubTurns{}, &stubAnswers{},
		&stubLifecycle{}, "sess-1")
	ctx := context.Background()

	if layers := deps.Prompts.Layers(ctx); layers != nil {
		t.Fatalf("Prompts.Layers 凭空给出了 %d 层（split 形态下没有 prompt stack）", len(layers))
	}
	if window := deps.Switches.SessionReleaseWindow(ctx); window != 0 {
		t.Fatalf("SessionReleaseWindow = %d，split 形态下没有这个口径", window)
	}
	if board := deps.ToolRecords.Board(ctx); board.Enabled || board.Total != 0 {
		t.Fatalf("ToolRecords.Board 给出了实质读数（%+v）：板上没有 tool_record.board", board)
	}
	if deps.ToolRecords.Enabled(ctx) {
		t.Fatalf("ToolRecords.Enabled = true（板上没有这条方法）")
	}
	if live := deps.WorkItems.SessionLive(ctx, "sess-1"); len(live.Messages) != 0 {
		t.Fatalf("WorkItems.SessionLive 给出了 %d 条消息", len(live.Messages))
	}

	unwiredNotesMu.Lock()
	defer unwiredNotesMu.Unlock()
	for _, grid := range []string{
		"prompt 前缀层（Prompts）｜port.Prompts",
		"策略旋钮（Switches）｜port.Switches",
	} {
		if !unwiredNotes[grid] {
			t.Fatalf("%s 被读了却没有留下原因（静默返回零值 = 让\"面板空白\"看起来像\"真的没有内容\"）", grid)
		}
	}
}

// ── 3) 装配面自身的一致性 ─────────────────────────────────────────────────

// TestDriverDependenciesLeavesNoGridNil 钉住"一格都不许交 nil"：
// `bridge.go` 有好几处直接调用而不判空（`Subagents.Detail` / `WorkItems` / `Queue`），
// 交 nil 就是把 panic 留在运行期。
func TestDriverDependenciesLeavesNoGridNil(t *testing.T) {
	deps := testDependencies(t, &stubReads{}, &stubCatalog{}, &stubTurns{}, &stubAnswers{},
		&stubLifecycle{}, "sess-1")

	grids := map[string]any{
		"Accounts": deps.Accounts, "Switches": deps.Switches, "Goals": deps.Goals,
		"RoleSettings": deps.RoleSettings, "Completion": deps.Completion, "History": deps.History,
		"ViewSnapshot": deps.ViewSnapshot, "Observations": deps.Observations,
		"SessionCatalog": deps.SessionCatalog, "Draft": deps.Draft, "Resume": deps.Resume,
		"Fork": deps.Fork, "Delete": deps.Delete, "Archive": deps.Archive, "Meta": deps.Meta,
		"SessionSubmit": deps.SessionSubmit, "Submission": deps.Submission, "Turn": deps.Turn,
		"Interaction": deps.Interaction, "Prompts": deps.Prompts, "Perf": deps.Perf,
		"MessageEdit": deps.MessageEdit, "Queue": deps.Queue, "Conversation": deps.Conversation,
		"HistorySearch": deps.HistorySearch, "References": deps.References,
		"WorkspaceCatalog": deps.WorkspaceCatalog, "WorkspaceActions": deps.WorkspaceActions,
		"Composer": deps.Composer, "Schedules": deps.Schedules, "WorkItems": deps.WorkItems,
		"Subagents": deps.Subagents, "RoleSessions": deps.RoleSessions, "ToolRecords": deps.ToolRecords,
		"SessionSSH": deps.SessionSSH,
	}
	for name, grid := range grids {
		// Observations/Residency 由端口决定（这里没给端口，就该是 nil——那是"没有板连接"，
		// 不是"这一格没接线"）。
		if name == "Observations" {
			continue
		}
		if grid == nil {
			t.Fatalf("%s 交了 nil：bridge.go 会直接调用它（panic 留在运行期）", name)
		}
	}
}

func assertUnwired(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望未接线错误（含 %q），实际是 nil", want)
	}
	var unwired *UnwiredError
	if !errors.As(err, &unwired) {
		t.Fatalf("期望 *UnwiredError，实际 %T: %v", err, err)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("错误文案要含 %q，实际 %q", want, err.Error())
	}
}
