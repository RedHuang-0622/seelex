package im

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// driver_test.go —— 驱动主循环判据（R-D1/R-D2/R-D3 的驱动侧）。
// 全部打在**假端口 + 假 adapter**上（hermetic）：路由、corr 去重、事件转呈。

// fakeDots 是 port.Dots 的假实现（注册表内容测试内写死）。
type fakeDots struct {
	dots  []dto.DotView
	limit int
}

func (f *fakeDots) ListDots(ctx context.Context) ([]dto.DotView, int, error) {
	return f.dots, f.limit, nil
}

// fakeTurns 记录提交过的回合。
type fakeTurns struct {
	mu      sync.Mutex
	started []port.TurnRequest
}

func (f *fakeTurns) StartTurn(ctx context.Context, request port.TurnRequest) (port.TurnReceipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = append(f.started, request)
	return port.TurnReceipt{Accepted: true, TurnID: "t-" + request.ClientMsgID}, nil
}

func (f *fakeTurns) StopTurn(ctx context.Context, request port.StopRequest) (port.StopReceipt, error) {
	return port.StopReceipt{Accepted: true}, nil
}

func (f *fakeTurns) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.started)
}

// fakeObservations 手工投递推送的假观察面。
type fakeObservations struct {
	mu   sync.Mutex
	ch   chan port.Push
	opts []port.ObservationOptions
}

func (f *fakeObservations) Observe(ctx context.Context, options port.ObservationOptions) (<-chan port.Push, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opts = append(f.opts, options)
	return f.ch, nil
}

func (f *fakeObservations) Ack(ctx context.Context, cursors map[string]uint64) error { return nil }

func (f *fakeObservations) push(push port.Push) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ch <- push
}

func (f *fakeObservations) observed() []port.ObservationOptions {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]port.ObservationOptions(nil), f.opts...)
}

// fakeAdapter 是测试用的平台假实现：Updates 由测试直接投递。
type fakeAdapter struct {
	updates chan Incoming
	sentMu  sync.Mutex
	sent    []Outgoing
}

func (f *fakeAdapter) Platform() string { return TelegramPlatform }
func (f *fakeAdapter) Updates(ctx context.Context) <-chan Incoming {
	return f.updates
}
func (f *fakeAdapter) Send(ctx context.Context, msg Outgoing) error {
	f.sentMu.Lock()
	defer f.sentMu.Unlock()
	f.sent = append(f.sent, msg)
	return nil
}
func (f *fakeAdapter) Close() error { return nil }
func (f *fakeAdapter) outgoing() []Outgoing {
	f.sentMu.Lock()
	defer f.sentMu.Unlock()
	return append([]Outgoing(nil), f.sent...)
}

func dotFixture(sessionID string) dto.DotView {
	return dto.DotView{
		ID: "dot-1", Name: "atlas", Plugin: "atlas", Status: dto.DotStatusBound,
		Channel: &dto.DotChannel{Platform: TelegramPlatform, ChatID: "42", Title: "值班群"},
		ConversationRef: &dto.DotConversationRef{
			DotID: "dot-1", SessionID: sessionID,
		},
		MasterSessionRef: &dto.ConversationSessionRef{
			Kind: dto.ConversationMain, SessionID: sessionID,
		},
	}
}

func TestDotTargetSessionIDPrefersDotConversationRef(t *testing.T) {
	view := dto.DotView{
		ID: "dot-1", Name: "atlas", Status: dto.DotStatusBound,
		ConversationRef:  &dto.DotConversationRef{DotID: "dot-1", SessionID: "s-dot-1"},
		MasterSessionRef: &dto.ConversationSessionRef{Kind: dto.ConversationMain, SessionID: "s-legacy-master"},
	}
	if got := dotTargetSessionID(view); got != "s-dot-1" {
		t.Fatalf("dotTargetSessionID = %q, want s-dot-1", got)
	}
	unbound := view
	unbound.Status = dto.DotStatusUnbound
	if got := dotTargetSessionID(unbound); got != "" {
		t.Fatalf("unbound dotTargetSessionID = %q, want empty", got)
	}
}

// eventPush 构造一条板 → 驱动的 event 推送：params 是 EventParams 形状
// （session_id/seq/payload，payload = HostEvent JSON——与 application/hub 的
// Event.Params() 同形，测试不复制它的代码，只钉住同一份形状）。
func eventPush(sessionID string, event contracthub.HostEvent) port.Push {
	hostEventJSON, err := json.Marshal(event)
	if err != nil {
		panic(err)
	}
	params, err := json.Marshal(map[string]any{
		"session_id": sessionID,
		"seq":        1,
		"kind":       "event",
		"payload":    json.RawMessage(hostEventJSON),
	})
	if err != nil {
		panic(err)
	}
	return port.Push{Method: port.PushEvent, SessionID: sessionID, Params: params}
}

func turnCompletedPush(sessionID, turnID string) port.Push {
	payload, _ := json.Marshal(map[string]any{"turn_id": turnID, "summary": "重构完成：分片已下沉 store/session"})
	return eventPush(sessionID, contracthub.HostEvent{
		Kind: contracthub.HostEventTurnCompleted, Payload: payload,
	})
}

func dotSendPush(sessionID string, send protocol.DotSendEvent) port.Push {
	payload, _ := json.Marshal(send)
	inner, _ := json.Marshal(contracthub.ApplicationEventPayload{
		Kind: string(protocol.EventDotSend), Payload: payload,
	})
	return eventPush(sessionID, contracthub.HostEvent{
		Kind: contracthub.HostEventApplication, Payload: inner,
	})
}

func waitOutgoing(t *testing.T, adapter *fakeAdapter, contains string) Outgoing {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		for _, msg := range adapter.outgoing() {
			if strings.Contains(msg.Text, contains) {
				return msg
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等出站 %q 超时；已发：%+v", contains, adapter.outgoing())
	return Outgoing{}
}

// TestDriverRoundTrip 主旅程：平台消息 → turn.on（corr=平台消息 id）→ ack；
// turn.completed → assistant 摘要转呈 chat。
func TestDriverRoundTrip(t *testing.T) {
	dots := &fakeDots{dots: []dto.DotView{dotFixture("s-master")}, limit: 8}
	turns := &fakeTurns{}
	observations := &fakeObservations{ch: make(chan port.Push, 16)}
	adapter := &fakeAdapter{updates: make(chan Incoming, 16)}
	ledger, err := NewCorrLedger(t.TempDir(), TelegramPlatform)
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Deps{Dots: dots, Turns: turns, Observations: observations}, adapter, Options{DriverID: "seelex-im"}, ledger)
	}()

	// 入站：一条平台消息。
	adapter.updates <- Incoming{
		ChatID: "42", ChatTitle: "值班群", MessageID: "1001", SenderID: "7",
		SenderName: "alice", Text: "帮我重构 store 分片逻辑",
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && turns.count() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if turns.count() != 1 {
		t.Fatalf("turn.on 未提交（count=%d）", turns.count())
	}
	request := turns.started[0]
	if request.SessionID != "s-master" || request.ClientMsgID != TelegramPlatform+":1001" {
		t.Fatalf("回合提交不符：session=%s corr=%s", request.SessionID, request.ClientMsgID)
	}
	// C-1：渠道上下文随回合过界。
	if request.Dot == nil || request.Dot.DotID != "dot-1" || request.Dot.ReplyTo != "1001" ||
		request.Dot.Channel == nil || request.Dot.Channel.Platform != TelegramPlatform {
		t.Fatalf("Dot 渠道上下文缺失：%+v", request.Dot)
	}
	waitOutgoing(t, adapter, "处理中")

	// 出站：回合完成 → 摘要转呈。
	observations.push(turnCompletedPush("s-master", "t-"+TelegramPlatform+":1001"))
	waitOutgoing(t, adapter, "重构完成")

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("驱动未随 ctx 退出")
	}
}

// TestDriverDedupesReplayedMessages —— R-D2：同一平台消息 id 重放 → 只产生一个回合。
func TestDriverDedupesReplayedMessages(t *testing.T) {
	dots := &fakeDots{dots: []dto.DotView{dotFixture("s-master")}, limit: 8}
	turns := &fakeTurns{}
	observations := &fakeObservations{ch: make(chan port.Push, 16)}
	adapter := &fakeAdapter{updates: make(chan Incoming, 16)}
	ledger, err := NewCorrLedger(t.TempDir(), TelegramPlatform)
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = Run(ctx, Deps{Dots: dots, Turns: turns, Observations: observations}, adapter, Options{DriverID: "seelex-im"}, ledger)
	}()

	message := Incoming{ChatID: "42", MessageID: "2001", SenderID: "7", Text: "重复投递的一条"}
	for i := 0; i < 3; i++ {
		adapter.updates <- message
		time.Sleep(50 * time.Millisecond)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && turns.count() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	if got := turns.count(); got != 1 {
		t.Fatalf("重放去重失败：turn.on 提交了 %d 次（应为 1）", got)
	}
}

// TestDriverRejectsUnboundChat 未绑定渠道如实告知（不投递回合）。
func TestDriverRejectsUnboundChat(t *testing.T) {
	dots := &fakeDots{dots: []dto.DotView{dotFixture("s-master")}, limit: 8}
	turns := &fakeTurns{}
	observations := &fakeObservations{ch: make(chan port.Push, 16)}
	adapter := &fakeAdapter{updates: make(chan Incoming, 16)}
	ledger, err := NewCorrLedger(t.TempDir(), TelegramPlatform)
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = Run(ctx, Deps{Dots: dots, Turns: turns, Observations: observations}, adapter, Options{DriverID: "seelex-im"}, ledger)
	}()

	adapter.updates <- Incoming{ChatID: "999", MessageID: "3001", SenderID: "7", Text: "hello?"}
	msg := waitOutgoing(t, adapter, "绑定")
	if msg.ChatID != "999" {
		t.Fatalf("告知发错了 chat：%+v", msg)
	}
	if turns.count() != 0 {
		t.Fatalf("未绑定 chat 不应产生回合（count=%d）", turns.count())
	}
}

// TestDriverForwardsDotSend master 主动发送（dot.send 事件）→ 平台。
func TestDriverForwardsDotSend(t *testing.T) {
	dots := &fakeDots{dots: []dto.DotView{dotFixture("s-master")}, limit: 8}
	turns := &fakeTurns{}
	observations := &fakeObservations{ch: make(chan port.Push, 16)}
	adapter := &fakeAdapter{updates: make(chan Incoming, 16)}
	ledger, err := NewCorrLedger(t.TempDir(), TelegramPlatform)
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = Run(ctx, Deps{Dots: dots, Turns: turns, Observations: observations}, adapter, Options{DriverID: "seelex-im"}, ledger)
	}()

	observations.push(dotSendPush("s-master", protocol.DotSendEvent{
		DotID: "dot-1", Text: "It turns to you for decisions：worker 在等审批",
	}))
	msg := waitOutgoing(t, adapter, "worker 在等审批")
	if msg.ChatID != "42" {
		t.Fatalf("dot.send 发错了 chat：%+v", msg)
	}
}

// TestDriverObservesMasterSessions 观察者注册键 = 绑定 master 会话集。
func TestDriverObservesMasterSessions(t *testing.T) {
	dots := &fakeDots{dots: []dto.DotView{dotFixture("s-master")}, limit: 8}
	observations := &fakeObservations{ch: make(chan port.Push, 16)}
	adapter := &fakeAdapter{updates: make(chan Incoming, 16)}
	ledger, err := NewCorrLedger(t.TempDir(), TelegramPlatform)
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = Run(ctx, Deps{Dots: dots, Turns: &fakeTurns{}, Observations: observations}, adapter, Options{DriverID: "seelex-im"}, ledger)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(observations.observed()) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	opts := observations.observed()
	if len(opts) != 1 {
		t.Fatalf("观察者注册了 %d 次", len(opts))
	}
	if opts[0].Kind != "im" || len(opts[0].SessionIDs) != 1 || opts[0].SessionIDs[0] != "s-master" {
		t.Fatalf("注册参数不符：%+v", opts[0])
	}
	cancel()
}

// TestDriverValidatesDeps 端口缺失显式失败（不摆 nil 假装成功）。
func TestDriverValidatesDeps(t *testing.T) {
	err := Run(context.Background(), Deps{}, &fakeAdapter{updates: make(chan Incoming)},
		Options{DriverID: "seelex-im"}, &CorrLedger{})
	if err == nil || !strings.Contains(err.Error(), "未接线") {
		t.Fatalf("缺端口应显式失败：%v", err)
	}
}
