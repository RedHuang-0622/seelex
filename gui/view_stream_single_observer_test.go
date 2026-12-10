package gui

// view_stream_single_observer_test.go —— W1 B 的判据：
//
// 真实传输（hubclient）**一条连接只能有一个观察者**。主观察者仍健在时，
// `ReplaySince` 的第二次 `observer.register` 必然被拒——那是"没有可补取的窗口"，
// 不是"丢帧"：事件本来就走这条在途流，回执落后只是延迟。
//
// 错误行为（本文件先红的那个）：把这次注册失败当成 Covered=false，于是在
// 回执稍微落后时投一条 `resync.required`，前端整份刷新。用户看到的就是
// "每发一次消息/每点一下都像全页刷新"。
//
// 真丢帧路径仍然必须 resync：板侧 `gap` 帧由 frameViewStream.pump 直接投
// `resync.required`（view_stream_test.go 已钉住），本文件不重复。

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// singleObserverObservations 顶替 hubclient 的"一条连接一个观察者"语义：
//
//	FromCursor == 0：主观察者注册，返回帧通道；
//	FromCursor > 0：第二次注册，与真 hubclient 一样**必然失败**。
type singleObserverObservations struct {
	pushes chan port.Push
	mu     sync.Mutex
	replay int
}

func newSingleObserverObservations() *singleObserverObservations {
	return &singleObserverObservations{pushes: make(chan port.Push, 16)}
}

func (fake *singleObserverObservations) Observe(_ context.Context, options port.ObservationOptions) (<-chan port.Push, error) {
	if options.FromCursor > 0 {
		fake.mu.Lock()
		fake.replay++
		fake.mu.Unlock()
		return nil, errors.New("hubclient: 本连接已注册过观察者")
	}
	return fake.pushes, nil
}

func (fake *singleObserverObservations) Ack(context.Context, map[string]uint64) error { return nil }

func (fake *singleObserverObservations) replayAttempts() int {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return fake.replay
}

// TestCatchUpDoesNotResyncWhenTheLiveObserverOwnsTheWindow 是 B 的主红用例：
// 已有主观察者时，回执落后不得升级成整份重装，也不得尝试第二次注册。
func TestCatchUpDoesNotResyncWhenTheLiveObserverOwnsTheWindow(t *testing.T) {
	app := &replayAwareFakeApplication{
		sessionAwareFakeApplication: &sessionAwareFakeApplication{fakeApplication: newFakeApplication()},
	}
	// 订阅键与事件会话对齐：本用例要测的是 catchUp 判定，不是会话漂移重订阅。
	app.snapshot.Session.ID = "s-1"
	deps := app.deps()
	observations := newSingleObserverObservations()
	deps.Observations = observations

	renderer := newAppliedRenderer(0)
	bridge, err := NewBridge(deps, Options{})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	bridge.Start(ctx, func(_ context.Context, name string, payload any) { renderer.emit(name, payload) })
	t.Cleanup(bridge.Stop)

	// 主观察者收三条事件，渲染层全部应用（同步点：不是"睡一会儿再赌"）。
	for seq := uint64(1); seq <= 3; seq++ {
		observations.pushes <- eventPush(t, "s-1", seq, string(application.EventMessageAdded), `{}`)
	}
	renderer.awaitCount(t, 3, 1)

	// 渲染层只确认到 1：回执落后于水位——这正是旧代码把它判成"丢帧"的输入。
	bridge.AckEvents(1)

	// 重推定时器 500ms 一轮，给两轮窗口足以观察到旧行为的 resync.required。
	time.Sleep(1200 * time.Millisecond)

	if got := renderer.kindCount(application.EventResyncRequired); got != 0 {
		t.Fatalf("主观察者健在时，回执落后不得升级为 resync.required，实得 %d 条", got)
	}
	if got := observations.replayAttempts(); got == 0 {
		t.Fatal("本用例必须经过 ReplaySince 的注册被拒分支（否则没测到降级语义）")
	}
}

// TestReplaySinceStillHonoursRealGap 保留真丢帧路径：补取真的被接受并回答 gap
// 时，Covered 必须仍是 false（否则"一刀切关掉 resync"会把真缺口吞掉）。
func TestReplaySinceStillHonoursRealGap(t *testing.T) {
	base := newFakeObservations()
	base.replay = []port.Push{{Method: port.PushGap}, {Method: port.PushSynced}}
	// newFakeObservations 不声明 SingleObserver：模拟"传输愿意回答补取"的板子。
	stream, err := openFrameViewStream(context.Background(), base, "s-1", 4, 0)
	if err != nil {
		t.Fatalf("openFrameViewStream: %v", err)
	}
	defer stream.Close()
	result := stream.ReplaySince(7)
	if result.Covered || len(result.Events) != 0 {
		t.Fatalf("被接受的补取回答了 gap，必须 Covered=false：%+v", result)
	}
}
