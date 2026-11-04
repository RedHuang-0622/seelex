package monoapp

// mono_observations_test.go —— W2 片 1 的判据：mono 形态的帧通道把订阅翻成帧，
// 且四种语义与板上口径一致。
//
// 判据不是"函数被调用了"，而是驱动侧真的收到什么：
//  1. 注册后第一帧是 `synced`（消费端据此知道"重放完了，后面是实时"）；
//  2. 事件帧能被 `push.HostEvent()` 解出 Kind/SessionID/Seq（解不出就是坏帧）；
//  3. `FromCursor` 落在重放窗口外 → 先 `gap`（= 必须整份重拉快照），再 `synced`；
//  4. 会话筛选只接受 0 或 1 个 session id：给两个就退化为全局订阅，不做进程内扇出。

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/kernel/event"
)

type fakeObservationSource struct {
	events   chan event.Event
	calls    []string
	closes   chan struct{}
	windowOK bool
}

func newFakeObservationSource() *fakeObservationSource {
	return &fakeObservationSource{events: make(chan event.Event, 8), closes: make(chan struct{}, 1)}
}

func (source *fakeObservationSource) Subscribe(int) event.Subscription {
	source.calls = append(source.calls, "Subscribe")
	return event.Subscription{Events: source.events}
}

func (source *fakeObservationSource) SubscribeSession(string, int) (event.Subscription, error) {
	source.calls = append(source.calls, "SubscribeSession")
	return event.Subscription{Events: source.events}, nil
}

func (source *fakeObservationSource) SubscribeSessionWithReplay(string, int, int) (event.Subscription, error) {
	source.calls = append(source.calls, "SubscribeSessionWithReplay")
	return event.Subscription{Events: source.events}, nil
}

// next 读下一帧，超时即判失败（不给"偶发慢"留后门）。
func next(t *testing.T, frames <-chan port.Push) port.Push {
	t.Helper()
	select {
	case frame := <-frames:
		return frame
	case <-time.After(2 * time.Second):
		t.Fatal("2s 内没有收到帧")
		return port.Push{}
	}
}

func TestMonoObservationsRegistersThenForwardsEventFrames(t *testing.T) {
	source := newFakeObservationSource()
	adapter := monoObservations{owner: source}
	frames, err := adapter.Observe(context.Background(), port.ObservationOptions{QueueCap: 4})
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if got := next(t, frames); got.Method != port.PushSynced {
		t.Fatalf("第一帧 = %q, want %q（注册完成标记）", got.Method, port.PushSynced)
	}
	source.events <- event.Event{
		Seq:       7,
		SessionID: "s-1",
		Kind:      event.EventChatChanged,
		Payload:   json.RawMessage(`{"running":true}`),
	}
	frame := next(t, frames)
	if frame.Method != port.PushEvent {
		t.Fatalf("第二帧 = %q, want %q", frame.Method, port.PushEvent)
	}
	if frame.SessionID != "s-1" || frame.Seq != 7 {
		t.Fatalf("帧归属错误：session=%q seq=%d", frame.SessionID, frame.Seq)
	}
	view, ok := frame.HostEvent()
	if !ok {
		t.Fatalf("事件帧解不出来（驱动会把它算作无法解释的帧）：%s", frame.Params)
	}
	if view.Kind != string(event.EventChatChanged) {
		t.Fatalf("kind = %q, want %q", view.Kind, event.EventChatChanged)
	}
	if string(view.Payload) != `{"running":true}` {
		t.Fatalf("载荷被改写了：%s", view.Payload)
	}
}

func TestMonoObservationsGapsWhenReplayWindowMissesCursor(t *testing.T) {
	source := newFakeObservationSource()
	adapter := monoObservations{owner: source}
	// 不带重放窗口的订阅：ReplaySince 返回 Covered=false，等价于"窗口补不齐"。
	frames, err := adapter.Observe(context.Background(), port.ObservationOptions{
		QueueCap: 4, FromCursor: 99, SessionIDs: []string{"s-1"},
	})
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if got := next(t, frames); got.Method != port.PushGap {
		t.Fatalf("第一帧 = %q, want %q（补不齐必须先叫缺口）", got.Method, port.PushGap)
	}
	if got := next(t, frames); got.Method != port.PushSynced {
		t.Fatalf("第二帧 = %q, want %q", got.Method, port.PushSynced)
	}
	if len(source.calls) != 1 || source.calls[0] != "SubscribeSessionWithReplay" {
		t.Fatalf("单会话应走带窗口的会话级订阅，实际调用：%v", source.calls)
	}
}

func TestMonoObservationsFallsBackToGlobalForMultiSession(t *testing.T) {
	source := newFakeObservationSource()
	adapter := monoObservations{owner: source}
	if _, err := adapter.Observe(context.Background(), port.ObservationOptions{
		QueueCap: 2, SessionIDs: []string{"a", "b"},
	}); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if len(source.calls) != 1 || source.calls[0] != "Subscribe" {
		t.Fatalf("多会话不做进程内扇出，应退化为全局订阅，实际调用：%v", source.calls)
	}
}

func TestMonoObservationsAckIsNoOp(t *testing.T) {
	adapter := monoObservations{owner: newFakeObservationSource()}
	if err := adapter.Ack(context.Background(), map[string]uint64{"s-1": 3}); err != nil {
		t.Fatalf("Ack 必须是空实现（进程内无跨进程队列）：%v", err)
	}
}

func TestMonoObservationsStopsOnContextCancel(t *testing.T) {
	source := newFakeObservationSource()
	adapter := monoObservations{owner: source}
	ctx, cancel := context.WithCancel(context.Background())
	frames, err := adapter.Observe(ctx, port.ObservationOptions{QueueCap: 4})
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	next(t, frames) // synced
	cancel()
	// pump 退出后不再转发：投一条事件，短窗口内不应出现 event 帧。
	source.events <- event.Event{Seq: 1, SessionID: "s-1", Kind: event.EventChatChanged}
	select {
	case frame := <-frames:
		if frame.Method == port.PushEvent {
			t.Fatalf("ctx 取消后仍在转发：%+v", frame)
		}
	case <-time.After(200 * time.Millisecond):
	}
}
