package headless

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/application"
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
	pushes chan port.Push
}

func (o *driverTestObservations) Observe(context.Context, port.ObservationOptions) (<-chan port.Push, error) {
	return o.pushes, nil
}

func (*driverTestObservations) Ack(context.Context, map[string]uint64) error { return nil }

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

var (
	_ port.Catalog          = (*driverTestCatalog)(nil)
	_ port.Reads            = driverTestReads{}
	_ port.Turns            = (*driverTestTurns)(nil)
	_ port.Answers          = (*driverTestAnswers)(nil)
	_ port.SessionLifecycle = (*driverTestLifecycle)(nil)
	_ port.Observations     = (*driverTestObservations)(nil)
)
