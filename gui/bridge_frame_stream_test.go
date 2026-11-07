package gui

// bridge_frame_stream_test.go —— W2 片 2 的端到端判据：绑上 `Observations`（帧通道）之后，
// Bridge 的投递与回执真的走帧，而不是偷偷退回进程内订阅。
//
// 为什么这条必须在 Bridge 层跑：`view_stream_test.go` 只验"帧翻得对"，而"管道是否真的
// 改吃帧"只有从 `Start` 一路走到 `AckEvents` 才看得出来——那里的回退分支（注册失败退回
// 进程内订阅）恰恰会把一处错的接线变成"看起来正常"。

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/application"
)

type frameEmitter struct {
	mu     sync.Mutex
	events []application.Event
	ready  chan struct{}
}

func newFrameEmitter() *frameEmitter {
	return &frameEmitter{ready: make(chan struct{}, 64)}
}

func (emitter *frameEmitter) emit(_ context.Context, name string, payload any) {
	if name != eventName {
		return
	}
	item, ok := payload.(application.Event)
	if !ok {
		return
	}
	emitter.mu.Lock()
	emitter.events = append(emitter.events, item)
	emitter.mu.Unlock()
	emitter.ready <- struct{}{}
}

func (emitter *frameEmitter) next(t *testing.T) application.Event {
	t.Helper()
	select {
	case <-emitter.ready:
	case <-time.After(3 * time.Second):
		t.Fatal("3s 内没有投递到渲染层")
		return application.Event{}
	}
	emitter.mu.Lock()
	defer emitter.mu.Unlock()
	return emitter.events[len(emitter.events)-1]
}

func TestBridgeRelaysFrameStreamWhenObservationsBound(t *testing.T) {
	app := newFakeApplication()
	// 给假快照一个真会话：草稿期（空会话）没有可记的游标，`observer.ack` 无从下手。
	app.snapshot.Session.ID = "s-frame"
	deps := app.deps()
	fake := newFakeObservations()
	deps.Observations = fake

	bridge, err := NewBridge(deps, Options{})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	emitter := newFrameEmitter()
	bridge.Start(ctx, emitter.emit)
	defer bridge.Stop()

	// 帧通道被真的注册了（而不是退回进程内订阅）。
	if len(fake.observed) == 0 {
		t.Fatal("绑了 Observations 却没有 register：管道退回了进程内订阅")
	}

	const sessionID = "s-frame"
	fake.pushes <- eventPush(t, sessionID, 5, string(application.EventMessageAdded), `{"id":"m-1"}`)
	if item := emitter.next(t); item.Kind != application.EventMessageAdded || item.Seq != 5 {
		t.Fatalf("渲染层收到的不是帧通道里那条事件：%+v", item)
	}

	// 回执要回给板（`observer.ack`）：游标按**事件所属会话**记，不是注册时的筛选值。
	bridge.AckEvents(5)
	select {
	case <-fake.ackCall:
	case <-time.After(3 * time.Second):
		t.Fatal("AckEvents 没有转成 observer.ack")
	}
	if got := fake.acked[sessionID]; got != 5 {
		t.Fatalf("ack 游标 = %d, want 5（键应为事件所属会话 %q）", got, sessionID)
	}
}

// 判据（B3c）：重订阅必须带上**记忆里的每会话游标**。旧的实现把 ackedSeq 清零、
// 注册时也不带 FromCursor —— "关旧订阅 → 建新订阅"的空窗里发布的事件从此无人补
// （切换丢消息的 GUI 侧根因）。记忆游标后，板上（B1 起）按 per-session 游标补播
// 重放环，空窗闭合。
func TestBridgeResubscribeCarriesRememberedSessionCursor(t *testing.T) {
	app := newFakeApplication()
	// 给假快照一个真会话：游标按事件所属会话记。
	app.snapshot.Session.ID = "s-cursor"
	deps := app.deps()
	fake := newFakeObservations()
	deps.Observations = fake

	bridge, err := NewBridge(deps, Options{})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	emitter := newFrameEmitter()
	bridge.Start(ctx, emitter.emit)
	defer bridge.Stop()

	fake.pushes <- eventPush(t, "s-cursor", 5, string(application.EventMessageAdded), `{"id":"m-1"}`)
	if item := emitter.next(t); item.Seq != 5 {
		t.Fatalf("渲染层应先收到 seq=5：%+v", item)
	}
	bridge.AckEvents(5)

	// 同会话重订阅（激活门重试 / 视图对齐都会走这里）。
	bridge.resubscribe()
	last := fake.observed[len(fake.observed)-1]
	if last.FromCursor != 5 {
		t.Fatalf("重订阅 FromCursor = %d，期望 5（记忆的每会话回执游标）", last.FromCursor)
	}
}
