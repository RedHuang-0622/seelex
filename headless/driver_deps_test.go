package headless

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/driver/boardview"
	"github.com/RedHuang-0622/seelex/driver/port"
)

type driverTestCatalog struct {
	sessions []port.SessionSummary
}

func (c *driverTestCatalog) ListSessions(context.Context) ([]port.SessionSummary, error) {
	return append([]port.SessionSummary(nil), c.sessions...), nil
}

type driverTestReads struct{}

func (driverTestReads) Snapshot(_ context.Context, sessionID string, _ int) (port.Snapshot, error) {
	return port.Snapshot{
		SessionID: sessionID,
		Title:     "headless 会话",
		Rows: []port.Row{{
			Seq:     7,
			ID:      "message-7",
			Role:    "assistant",
			Content: "来自板上的回答",
			At:      time.Unix(1_700_000_000, 0).UTC(),
		}},
		Window: port.Window{WindowSize: 20, NextBeforeSeq: 7},
	}, nil
}

func (driverTestReads) History(_ context.Context, sessionID string, beforeSeq uint64, _ int) (port.HistoryPage, error) {
	return port.HistoryPage{
		SessionID: sessionID,
		Rows: []port.Row{{
			Seq:     beforeSeq,
			ID:      "seam",
			Role:    "user",
			Content: "接缝行",
		}},
		Window: port.Window{WindowSize: 20, SeamFound: true},
	}, nil
}

type driverTestTurns struct {
	mu       sync.Mutex
	start    port.TurnRequest
	stop     port.StopRequest
	accepted bool
}

func (t *driverTestTurns) StartTurn(_ context.Context, request port.TurnRequest) (port.TurnReceipt, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.start = request
	return port.TurnReceipt{Accepted: t.accepted, TurnID: "turn-1", Seq: 11}, nil
}

func (t *driverTestTurns) StopTurn(_ context.Context, request port.StopRequest) (port.StopReceipt, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stop = request
	return port.StopReceipt{Accepted: t.accepted, Seq: 12}, nil
}

type driverTestAnswers struct {
	request port.AnswerRequest
}

func (a *driverTestAnswers) AnswerInteraction(_ context.Context, request port.AnswerRequest) (port.AnswerReceipt, error) {
	a.request = request
	return port.AnswerReceipt{Accepted: true, InteractionID: request.InteractionID, OptionID: request.OptionID}, nil
}

type driverTestLifecycle struct {
	created  port.CreateSessionRequest
	resumed  string
	selected string
}

func (l *driverTestLifecycle) CreateSession(_ context.Context, request port.CreateSessionRequest) (port.CreateSessionReceipt, error) {
	l.created = request
	l.selected = request.SessionID
	return port.CreateSessionReceipt{
		Created: true,
		Session: port.SessionSummary{SessionID: request.SessionID, Title: request.Title},
	}, nil
}

func (l *driverTestLifecycle) ResumeSession(_ context.Context, sessionID string) (port.ResumeSessionReceipt, error) {
	l.resumed = sessionID
	l.selected = sessionID
	return port.ResumeSessionReceipt{SessionID: sessionID, State: "active", Epoch: 3}, nil
}

func (*driverTestLifecycle) EvictSession(context.Context, string) (port.EvictSessionReceipt, error) {
	return port.EvictSessionReceipt{}, nil
}

func (*driverTestLifecycle) SetSessionPinned(context.Context, string, bool) (port.PinReceipt, error) {
	return port.PinReceipt{}, nil
}

type driverTestObservations struct {
	pushes     chan port.Push
	unobserved bool
	options    port.ObservationOptions
}

type driverTestSwitches struct {
	port.SwitchActions
	sessionID string
	profile   string
	desktop   bool
}

type driverTestWorkspaceWrites struct {
	port.WorkspaceWriteActions
	sessionID   string
	workspaceID string
}

func (writes *driverTestWorkspaceWrites) BindWorkspaceFor(_ context.Context, sessionID, workspaceID string) error {
	writes.sessionID = sessionID
	writes.workspaceID = workspaceID
	return nil
}

type driverTestWorkspaceReads struct {
	port.WorkspaceReadActions
	before port.WorkspaceCatalogSnapshot
	after  port.WorkspaceCatalogSnapshot
	calls  int
}

type driverWaitReads struct {
	port.Reads
	calls int
}

func (reads *driverWaitReads) Snapshot(_ context.Context, sessionID string, _ int) (port.Snapshot, error) {
	reads.calls++
	revision := uint64(2)
	if reads.calls == 1 {
		revision = 1
	}
	view := application.Snapshot{
		Revision: revision,
		Session:  application.SessionState{ID: sessionID},
		Conversation: []application.Message{{
			ID: "message-1", Role: "assistant", Content: "done",
		}},
		Chat: application.ChatState{
			Running: reads.calls == 1, RequestID: "request-1",
		},
	}
	raw, err := json.Marshal(view)
	if err != nil {
		return port.Snapshot{}, err
	}
	return port.Snapshot{SessionID: sessionID, View: raw}, nil
}

func (reads *driverTestWorkspaceReads) WorkspaceCatalogFor(context.Context, string) (port.WorkspaceCatalogSnapshot, error) {
	reads.calls++
	if reads.calls == 1 {
		return reads.before, nil
	}
	return reads.after, nil
}

func (switches *driverTestSwitches) SetPermissionProfileFor(_ context.Context, sessionID, profile string) (string, error) {
	switches.sessionID = sessionID
	switches.profile = profile
	return profile, nil
}

func (switches *driverTestSwitches) SetAllowDesktopFor(_ context.Context, sessionID string, on bool) (bool, error) {
	switches.sessionID = sessionID
	switches.desktop = on
	return on, nil
}

func (o *driverTestObservations) Observe(_ context.Context, options port.ObservationOptions) (<-chan port.Push, error) {
	o.options = options
	return o.pushes, nil
}

func (*driverTestObservations) Ack(context.Context, map[string]uint64) error { return nil }

func (o *driverTestObservations) Unobserve(context.Context) error {
	o.unobserved = true
	return nil
}

func driverTestPorts() DriverPortSet {
	return DriverPortSet{
		Catalog: &driverTestCatalog{sessions: []port.SessionSummary{{
			SessionID: "sess-1",
			Title:     "会话一",
			UpdatedAt: time.Unix(1_700_000_100, 0).UTC(),
		}}},
		Reads:        driverTestReads{},
		Lifecycle:    &driverTestLifecycle{},
		Turns:        &driverTestTurns{accepted: true},
		Answers:      &driverTestAnswers{},
		Observations: &driverTestObservations{pushes: make(chan port.Push, 4)},
	}
}

func TestDriverDependenciesUseOnlyUnifiedPorts(t *testing.T) {
	ports := driverTestPorts()
	turns := ports.Turns.(*driverTestTurns)
	answers := ports.Answers.(*driverTestAnswers)
	lifecycle := ports.Lifecycle.(*driverTestLifecycle)
	seen := make([]string, 0, 1)

	deps, view := DriverDependencies(ports, DriverOptions{
		DriverID:         "headless-test",
		InitialSessionID: "sess-1",
		Report:           func(message string) { seen = append(seen, message) },
	})
	if view == nil || view.SessionID() != "sess-1" {
		t.Fatalf("驱动侧视图没有从 InitialSessionID 初始化：%+v", view)
	}
	if deps.Events == nil || deps.Snapshot == nil || deps.Turn == nil ||
		deps.Submission == nil || deps.Draft == nil || deps.Resume == nil ||
		deps.Fork == nil || deps.Interaction == nil || deps.History == nil ||
		deps.Catalog == nil || deps.Workspace == nil || deps.Policy == nil ||
		deps.Perf == nil || deps.ToolRecords == nil || deps.Roles == nil ||
		deps.Goal == nil || deps.Subagents == nil {
		t.Fatalf("端口装配留下了 nil 格（未接线也必须交出可报错实现）：%+v", deps)
	}

	snapshot, err := deps.Snapshot.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snapshot.Session.ID != "sess-1" || len(snapshot.Conversation) != 1 ||
		snapshot.Conversation[0].Content != "来自板上的回答" {
		t.Fatalf("板上快照没有投影成 headless 的外部形状：%+v", snapshot)
	}

	if err := deps.Submission.Submit(context.Background(), "发到板上"); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if turns.start.SessionID != "sess-1" || turns.start.Text != "发到板上" || turns.start.ClientMsgID == "" {
		t.Fatalf("Submit 没有走 turn.on 的端口形状：%+v", turns.start)
	}

	if err := deps.Resume.Resume("sess-2"); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if lifecycle.resumed != "sess-2" || view.SessionID() != "sess-2" {
		t.Fatalf("Resume 没有同时唤醒会话并切驱动视图：resumed=%q view=%q", lifecycle.resumed, view.SessionID())
	}
	if err := deps.Interaction.Resolve(context.Background(), "decision-1", "allow"); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if answers.request.SessionID != "sess-2" || answers.request.InteractionID != "decision-1" {
		t.Fatalf("Resolve 没有走 interaction.answer 的端口形状：%+v", answers.request)
	}

	sessions := deps.Catalog.ListSessions()
	if len(sessions) != 1 || sessions[0].ID != "sess-1" || sessions[0].Name != "会话一" {
		t.Fatalf("session.list 没有投影成 headless 目录形状：%+v", sessions)
	}
	if len(seen) != 0 {
		t.Fatalf("已接格不应产生降级上报：%v", seen)
	}
	if err := deps.Workspace.BindWorkspace("workspace-1"); err == nil ||
		!strings.Contains(err.Error(), "workspace") {
		t.Fatalf("未接线的 workspace 必须点名缺的 RPC，实得 %v", err)
	}
	if len(seen) != 1 || !strings.Contains(seen[0], "workspace.write") {
		t.Fatalf("未接格必须把缺的 RPC 上报一次：%v", seen)
	}
}

func TestDriverPolicyRoutesToCurrentViewSession(t *testing.T) {
	switches := &driverTestSwitches{}
	ports := driverTestPorts()
	ports.Switches = switches
	deps, view := DriverDependencies(ports, DriverOptions{InitialSessionID: "sess-policy"})
	if view.SessionID() != "sess-policy" {
		t.Fatalf("view session = %q", view.SessionID())
	}

	applied, err := deps.Policy.SetPermissionProfile("full")
	if err != nil {
		t.Fatalf("SetPermissionProfile: %v", err)
	}
	if applied != "full" || switches.sessionID != "sess-policy" || switches.profile != "full" {
		t.Fatalf("policy route = applied=%q session=%q profile=%q", applied, switches.sessionID, switches.profile)
	}

	desktop, err := deps.Policy.SetAllowDesktop(true)
	if err != nil || !desktop {
		t.Fatalf("SetAllowDesktop = %v, %v", desktop, err)
	}
	if switches.sessionID != "sess-policy" || !switches.desktop {
		t.Fatalf("desktop route = session=%q allow=%v", switches.sessionID, switches.desktop)
	}
}

func TestDriverWorkspaceCreatesHubSessionBeforeSwitchingWorkspace(t *testing.T) {
	writes := &driverTestWorkspaceWrites{}
	reads := &driverTestWorkspaceReads{
		before: port.WorkspaceCatalogSnapshot{
			SessionWorkspaces: map[string]string{"old-session": "old-workspace"},
		},
		after: port.WorkspaceCatalogSnapshot{
			SessionWorkspaces: map[string]string{
				"old-session": "old-workspace",
				"new-session": "new-workspace",
			},
		},
	}
	ports := driverTestPorts()
	ports.Workspace = writes
	ports.WorkspaceRead = reads
	deps, view := DriverDependencies(ports, DriverOptions{InitialSessionID: "old-session"})

	if err := deps.Workspace.BindWorkspace("new-workspace"); err != nil {
		t.Fatalf("BindWorkspace: %v", err)
	}
	if writes.sessionID == "old-session" || writes.sessionID != view.SessionID() || writes.workspaceID != "new-workspace" {
		t.Fatalf("workspace write route = session=%q workspace=%q", writes.sessionID, writes.workspaceID)
	}
}

func TestDriverDraftBeginWakesNewSessionBeforeWorkspaceBinding(t *testing.T) {
	lifecycle := &driverTestLifecycle{}
	ports := driverTestPorts()
	ports.Lifecycle = lifecycle
	deps, view := DriverDependencies(ports, DriverOptions{})

	if err := deps.Draft.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if lifecycle.created.SessionID == "" || lifecycle.resumed != lifecycle.created.SessionID {
		t.Fatalf("created/resumed = %q/%q", lifecycle.created.SessionID, lifecycle.resumed)
	}
	if view.SessionID() != lifecycle.created.SessionID {
		t.Fatalf("view session = %q, want %q", view.SessionID(), lifecycle.created.SessionID)
	}
}

func TestProjectHeadlessSnapshotPrefersSessiondViewIdentity(t *testing.T) {
	viewSnapshot := application.Snapshot{
		Revision: 7,
		Session:  application.SessionState{ID: "fresh-session", Name: "fresh"},
		Conversation: []application.Message{{
			ID: "message-1", Role: "assistant", Content: "from view", EventSeq: 7,
		}},
	}
	raw, err := json.Marshal(viewSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	var cache boardview.Cache
	got := projectHeadlessSnapshot(port.Snapshot{
		SessionID: "old-session", Title: "old", View: raw,
		Window: port.Window{WindowSize: 20},
	}, &cache)
	if got.Session.ID != "fresh-session" || got.Session.Name != "fresh" {
		t.Fatalf("projected session = %+v", got.Session)
	}
	if len(got.Conversation) != 1 || got.Conversation[0].Content != "from view" {
		t.Fatalf("projected conversation = %+v", got.Conversation)
	}
}

func TestDriverWaitForIdleUsesSessiondRunningState(t *testing.T) {
	var view DriverView
	view.Select("session-wait")
	reads := &driverWaitReads{}
	turn := &driverTurn{
		view:  &view,
		turns: &driverTestTurns{accepted: true},
		reads: reads,
	}
	view.markTurnSubmitted("session-wait", 0, "", 0, 0)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := turn.WaitForIdle(ctx); err != nil {
		t.Fatalf("WaitForIdle: %v", err)
	}
	if reads.calls < 2 {
		t.Fatalf("WaitForIdle returned before observing running -> idle: calls=%d", reads.calls)
	}
	if pending, _, _, _, _, _, _ := view.pendingTurnSnapshot(); pending {
		t.Fatal("WaitForIdle left the turn pending")
	}
}

func TestDriverDependenciesProjectEventPushes(t *testing.T) {
	ports := driverTestPorts()
	pushes := ports.Observations.(*driverTestObservations).pushes
	deps, _ := DriverDependencies(ports, DriverOptions{InitialSessionID: "sess-1"})
	subscription := deps.Events.Subscribe(8)
	defer subscription.Close()

	pushes <- port.Push{
		Method:    port.PushEvent,
		SessionID: "sess-1",
		Seq:       9,
		Params:    []byte(`{"payload":{"kind":"turn.started","at":"2026-11-04T10:00:00Z","payload":{"turn_id":"turn-9"}}}`),
	}
	select {
	case event := <-subscription.Events:
		if event.Kind != application.EventKind("turn.started") || event.SessionID != "sess-1" ||
			string(event.Payload) != `{"turn_id":"turn-9"}` {
			t.Fatalf("推送没有被投影成 headless 事件形状：%+v payload=%s", event, event.Payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("2s 内没有收到投影后的板事件")
	}
}

func TestDriverObserverIDIsUniquePerFrontendInstance(t *testing.T) {
	_, first := DriverDependencies(driverTestPorts(), DriverOptions{DriverID: "seelex-headless"})
	_, second := DriverDependencies(driverTestPorts(), DriverOptions{DriverID: "seelex-headless"})
	if first.driverID != "seelex-headless" || second.driverID != "seelex-headless" {
		t.Fatalf("driver kind lost: first=%q second=%q", first.driverID, second.driverID)
	}
	if first.observerID == "" || second.observerID == "" || first.observerID == second.observerID {
		t.Fatalf("observer IDs must be non-empty and unique: first=%q second=%q",
			first.observerID, second.observerID)
	}
}

func TestDriverSubscriptionCloseUnobservesHub(t *testing.T) {
	ports := driverTestPorts()
	observations := ports.Observations.(*driverTestObservations)
	deps, _ := DriverDependencies(ports, DriverOptions{
		DriverID: "seelex-headless", InitialSessionID: "sess-1",
	})
	contextual := deps.Events.(contextualEvents)
	subscription, err := contextual.SubscribeContext(context.Background(), 8)
	if err != nil {
		t.Fatal(err)
	}
	subscription.Close()
	if !observations.unobserved {
		t.Fatal("closing the headless event subscription must unregister the hub observer")
	}
	if len(observations.options.SessionIDs) != 1 || observations.options.SessionIDs[0] != "sess-1" {
		t.Fatalf("headless observer must attach to the current view session, got %+v", observations.options)
	}
}

var (
	_ port.Catalog          = (*driverTestCatalog)(nil)
	_ port.Reads            = driverTestReads{}
	_ port.Turns            = (*driverTestTurns)(nil)
	_ port.Answers          = (*driverTestAnswers)(nil)
	_ port.SessionLifecycle = (*driverTestLifecycle)(nil)
	_ port.Observations     = (*driverTestObservations)(nil)
)
