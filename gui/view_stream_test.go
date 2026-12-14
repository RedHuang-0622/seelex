package gui

// view_stream_test.go —— W2 片 2 的判据：GUI 事件管道在**帧通道**上拿到的东西，
// 与它在进程内订阅上拿到的东西语义一致（否则"换成跨进程"就是行为变更而不是搬家）。
//
// 五条判据对着五处真实用法：
//  1. `event` 帧 → `application.Event`（kind/payload/seq 都对得上，游标推进）；
//  2. `gap` 帧 → 一条显式 `resync.required`（不许静默跳过，否则界面停在旧状态）；
//  3. `synced` 帧不投给渲染层（那是传输层信号，不是内容）；
//  4. `ReplaySince` 用 `FromCursor` 重注册补取，`gap` 即 `Covered=false`；
//  5. `Ack` 把渲染层回执以会话为键回给板（`observer.ack`）。

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/driver/port"
)

type fakeObservations struct {
	pushes     chan port.Push
	replay     []port.Push
	observed   []port.ObservationOptions
	acked      map[string]uint64
	ackCall    chan struct{}
	unobserved int
}

func newFakeObservations() *fakeObservations {
	return &fakeObservations{
		pushes:  make(chan port.Push, 8),
		acked:   map[string]uint64{},
		ackCall: make(chan struct{}, 8),
	}
}

func (fake *fakeObservations) Observe(_ context.Context, options port.ObservationOptions) (<-chan port.Push, error) {
	fake.observed = append(fake.observed, options)
	if options.FromCursor > 0 {
		// 补取注册：把预置的 replay 段灌进一条新通道。
		channel := make(chan port.Push, len(fake.replay)+2)
		for _, push := range fake.replay {
			channel <- push
		}
		close(channel)
		return channel, nil
	}
	return fake.pushes, nil
}

func (fake *fakeObservations) Ack(_ context.Context, cursors map[string]uint64) error {
	for key, value := range cursors {
		fake.acked[key] = value
	}
	fake.ackCall <- struct{}{}
	return nil
}

func (fake *fakeObservations) Unobserve(context.Context) error {
	fake.unobserved++
	return nil
}

func eventPush(t *testing.T, sessionID string, seq uint64, kind string, payload string) port.Push {
	t.Helper()
	body, err := json.Marshal(struct {
		Payload port.HostEventView `json:"payload"`
	}{Payload: port.HostEventView{Kind: kind, Payload: json.RawMessage(payload)}})
	if err != nil {
		t.Fatalf("构造帧失败：%v", err)
	}
	return port.Push{Method: port.PushEvent, SessionID: sessionID, Seq: seq, Params: body}
}

func readEvent(t *testing.T, events <-chan application.Event) application.Event {
	t.Helper()
	select {
	case item := <-events:
		return item
	case <-time.After(2 * time.Second):
		t.Fatal("2s 内没有事件")
		return application.Event{}
	}
}

func TestFrameViewStreamForwardsEventFrames(t *testing.T) {
	fake := newFakeObservations()
	stream, err := openFrameViewStream(context.Background(), fake, "s-1", 4, 0)
	if err != nil {
		t.Fatalf("openFrameViewStream: %v", err)
	}
	defer stream.Close()
	if len(fake.observed) != 1 || len(fake.observed[0].SessionIDs) != 2 || fake.observed[0].SessionIDs[0] != "s-1" || fake.observed[0].SessionIDs[1] != boardStreamID {
		t.Fatalf("注册参数没带会话筛选：%+v", fake.observed)
	}
	fake.pushes <- eventPush(t, "s-1", 12, string(application.EventMessageAdded), `{"running":true}`)
	item := readEvent(t, stream.Events())
	if item.Kind != application.EventMessageAdded || item.SessionID != "s-1" || item.Seq != 12 {
		t.Fatalf("帧没翻对：%+v", item)
	}
	if string(item.Payload) != `{"running":true}` {
		t.Fatalf("载荷被改写：%s", item.Payload)
	}
	if stream.Watermark() != 12 {
		t.Fatalf("游标没推进：%d", stream.Watermark())
	}
}

func TestFrameViewStreamTurnsGapIntoResyncRequired(t *testing.T) {
	fake := newFakeObservations()
	stream, err := openFrameViewStream(context.Background(), fake, "s-1", 4, 0)
	if err != nil {
		t.Fatalf("openFrameViewStream: %v", err)
	}
	defer stream.Close()
	fake.pushes <- port.Push{Method: port.PushGap}
	if item := readEvent(t, stream.Events()); item.Kind != application.EventResyncRequired {
		t.Fatalf("gap 帧应变成 resync.required，实际 %q", item.Kind)
	}
	fake.pushes <- port.Push{Method: port.PushLocalGap}
	if item := readEvent(t, stream.Events()); item.Kind != application.EventResyncRequired {
		t.Fatalf("local.gap 帧应变成 resync.required，实际 %q", item.Kind)
	}
}

func TestFrameViewStreamIgnoresSyncedFrame(t *testing.T) {
	fake := newFakeObservations()
	stream, err := openFrameViewStream(context.Background(), fake, "s-1", 4, 0)
	if err != nil {
		t.Fatalf("openFrameViewStream: %v", err)
	}
	defer stream.Close()
	fake.pushes <- port.Push{Method: port.PushSynced}
	fake.pushes <- eventPush(t, "s-1", 3, string(application.EventMessageAdded), `{}`)
	// 若 synced 被误投，这里读到的就是它而不是后面那条事件。
	if item := readEvent(t, stream.Events()); item.Kind != application.EventMessageAdded {
		t.Fatalf("synced 不该投给渲染层，实际先收到 %q", item.Kind)
	}
}

func TestFrameViewStreamReplayUsesFromCursorAndHonoursGap(t *testing.T) {
	fake := newFakeObservations()
	stream, err := openFrameViewStream(context.Background(), fake, "s-1", 4, 0)
	if err != nil {
		t.Fatalf("openFrameViewStream: %v", err)
	}
	defer stream.Close()
	fake.replay = []port.Push{
		eventPush(t, "s-1", 8, string(application.EventMessageAdded), `{}`),
		eventPush(t, "s-1", 9, string(application.EventMessageAdded), `{}`),
		{Method: port.PushSynced},
	}
	result := stream.ReplaySince(7)
	if !result.Covered || len(result.Events) != 2 {
		t.Fatalf("补取应 covered 且拿到 2 条：%+v", result)
	}
	if fake.observed[len(fake.observed)-1].FromCursor != 7 {
		t.Fatalf("补取注册没带 FromCursor=7：%+v", fake.observed[len(fake.observed)-1])
	}
	fake.replay = []port.Push{{Method: port.PushGap}, {Method: port.PushSynced}}
	if result := stream.ReplaySince(7); result.Covered || len(result.Events) != 0 {
		t.Fatalf("gap 之后的补取必须 Covered=false（调用方整份重拉）：%+v", result)
	}
}

func TestFrameViewStreamAckForwardsSessionCursor(t *testing.T) {
	fake := newFakeObservations()
	stream, err := openFrameViewStream(context.Background(), fake, "s-1", 4, 0)
	if err != nil {
		t.Fatalf("openFrameViewStream: %v", err)
	}
	defer stream.Close()
	stream.Ack(21)
	select {
	case <-fake.ackCall:
	case <-time.After(2 * time.Second):
		t.Fatal("Ack 没有回给板")
	}
	if fake.acked["s-1"] != 21 {
		t.Fatalf("ack 游标 = %d, want 21", fake.acked["s-1"])
	}
}

func TestFrameViewStreamBoardEventDoesNotPolluteSessionCursor(t *testing.T) {
	fake := newFakeObservations()
	stream, err := openFrameViewStream(context.Background(), fake, "s-1", 4, 0)
	if err != nil {
		t.Fatalf("openFrameViewStream: %v", err)
	}
	defer stream.Close()

	fake.pushes <- eventPush(t, "s-1", 5, string(application.EventMessageAdded), `{}`)
	item := readEvent(t, stream.Events())
	if item.Seq != 5 {
		t.Fatalf("会话事件 seq = %d, want 5", item.Seq)
	}
	// @board 流自己的 seq 往往远大于会话流：若它推进 lastSeq，Watermark 与
	// Cursor 都会带上一个不属于本会话的高水位。
	fake.pushes <- port.Push{
		Method: port.PushBoardEvent, SessionID: boardStreamID, Seq: 500,
		Params: []byte(`{"payload":{"kind":"sessions.changed","session_id":"other-session"}}`),
	}
	board := readEvent(t, stream.Events())
	if board.Kind != application.EventBoardEvent || board.SessionID != "other-session" {
		t.Fatalf("board.event 投影错误：%+v", board)
	}
	if got := stream.Watermark(); got != 5 {
		t.Fatalf("板级事件污染会话水位：Watermark=%d, want 5", got)
	}
	if sessionID, seq := stream.Cursor(); sessionID != "s-1" || seq != 5 {
		t.Fatalf("板级事件污染会话游标：Cursor=(%q,%d), want (s-1,5)", sessionID, seq)
	}
}

func TestFrameViewStreamCloseReleasesObserverOnce(t *testing.T) {
	fake := newFakeObservations()
	stream, err := openFrameViewStream(context.Background(), fake, "s-1", 4, 0)
	if err != nil {
		t.Fatalf("openFrameViewStream: %v", err)
	}
	stream.Close()
	stream.Close()
	if fake.unobserved != 1 {
		t.Fatalf("Close 注销观察者 %d 次，期望恰好 1 次；不注销会让下一次 session filter 注册被拒绝", fake.unobserved)
	}
}
