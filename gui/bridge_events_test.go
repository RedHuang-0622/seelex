package gui

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/application"
)

// replayAwareFakeApplication 是带重放窗口订阅的宿主桩（C4）。
//
//	droppedSeq  模拟 Go→WebView 这条腿丢掉一条载荷（EventEmitter 无返回值，
//	            Bridge 从投递本身永远看不到这种丢失）。
//	replayLimit > 0 时把重放窗口压到很小（推队列不变，仍按 QueueCap），
//	            用于覆盖"窗口淘汰后必须整份重拉"。
type replayAwareFakeApplication struct {
	*sessionAwareFakeApplication
	droppedSeq   uint64
	replayLimit  int
	observations *hubObservations
}

// currentSubscription 是当前注册出来的底层订阅（C4 用例要拿它等水位）。
func (fake *replayAwareFakeApplication) currentSubscription() application.Subscription {
	return fake.observations.subscription
}

func (fake *replayAwareFakeApplication) replayRequestCount() int {
	fake.observations.mu.Lock()
	defer fake.observations.mu.Unlock()
	return fake.observations.replayRequests
}

// deps 装配帧通道：W2 片 3 之后 GUI 只有这一条事件通道（`observer.register`）。
func (fake *replayAwareFakeApplication) deps() Dependencies {
	deps := fake.sessionAwareFakeApplication.deps()
	observations := newHubObservations(fake.hub)
	observations.replayLimit = fake.replayLimit
	fake.observations = observations
	deps.Observations = observations
	return deps
}

// appliedRenderer 模拟渲染层落地：记录每个 delivery_seq 被应用几次与事件类型，
// 并可丢弃指定序号的首次投递。
type appliedRenderer struct {
	mu      sync.Mutex
	counts  map[uint64]int
	kinds   map[application.EventKind]int
	dropSeq uint64
}

func newAppliedRenderer(dropSeq uint64) *appliedRenderer {
	return &appliedRenderer{
		counts:  make(map[uint64]int),
		kinds:   make(map[application.EventKind]int),
		dropSeq: dropSeq,
	}
}

func (renderer *appliedRenderer) emit(name string, payload any) {
	if name != eventName {
		return
	}
	item, ok := payload.(application.Event)
	if !ok {
		return
	}
	renderer.mu.Lock()
	defer renderer.mu.Unlock()
	if renderer.dropSeq != 0 && item.DeliverySeq == renderer.dropSeq && renderer.counts[item.DeliverySeq] == 0 {
		renderer.dropSeq = 0 // 只丢一次：之后到达的同序号事件正是重推
		return
	}
	renderer.counts[item.DeliverySeq]++
	renderer.kinds[item.Kind]++
}

func (renderer *appliedRenderer) count(seq uint64) int {
	renderer.mu.Lock()
	defer renderer.mu.Unlock()
	return renderer.counts[seq]
}

func (renderer *appliedRenderer) kindCount(kind application.EventKind) int {
	renderer.mu.Lock()
	defer renderer.mu.Unlock()
	return renderer.kinds[kind]
}

// awaitCount 等待某个 delivery_seq 至少被应用 want 次。
func (renderer *appliedRenderer) awaitCount(t *testing.T, seq uint64, want int) {
	t.Helper()
	if err := renderer.pollUntil(func() bool { return renderer.count(seq) >= want }); err != nil {
		t.Fatalf("delivery_seq %d applied %d times, want >= %d: %v", seq, renderer.count(seq), want, err)
	}
}

// awaitKind 等待某个事件类型至少到达 want 次。
func (renderer *appliedRenderer) awaitKind(t *testing.T, kind application.EventKind, want int) {
	t.Helper()
	if err := renderer.pollUntil(func() bool { return renderer.kindCount(kind) >= want }); err != nil {
		t.Fatalf("kind %s arrived %d times, want >= %d: %v", kind, renderer.kindCount(kind), want, err)
	}
}

func (renderer *appliedRenderer) pollUntil(ready func() bool) error {
	// 5s 是**故障看门狗**，不是断言的一部分：这里等的是"某条事件被应用"这件
	// 事件，期限只负责"永远等不到时把测试快些判死"。重推节奏是
	// eventResendDelay(500ms) × eventResendMaxTries(3) = 1.5s 内跑完全部尝试，
	// 所以真信号最迟 1.5s 落地；反过来，实测到的失败症状是"一条都没到"
	// （kind resync.required arrived 0 times），不是"来晚了"——把期限调大只是
	// 让同一处红灯慢 5 秒出现，掩盖真正断掉的那条信号。
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ready() {
			return nil
		}
		time.Sleep(5 * time.Millisecond)
	}
	return context.DeadlineExceeded
}

// awaitWatermark 等待 hub 给本订阅分配到 at least 序号（作为发布的同步点）。
func awaitWatermark(t *testing.T, subscription application.Subscription, atLeast uint64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if subscription.DeliveryWatermark() >= atLeast {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("delivery watermark = %d, want >= %d", subscription.DeliveryWatermark(), atLeast)
}

func startReplayBridge(t *testing.T, app *replayAwareFakeApplication, renderer *appliedRenderer) *Bridge {
	t.Helper()
	bridge, err := NewBridge(app.deps(), Options{})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	bridge.Start(ctx, func(_ context.Context, name string, payload any) { renderer.emit(name, payload) })
	t.Cleanup(bridge.Stop)
	return bridge
}

// TestBridgeResendsEventsTheRendererHasNotAcked 是 C4 的主场景：Go→WebView 丢了
// 一条事件，Bridge 从投递本身无从得知，只能靠渲染层回执的水位发现落后，并从
// 订阅的重放窗口增量重推。重推是幂等的（渲染层按 delivery_seq 去重）。
func TestBridgeResendsEventsTheRendererHasNotAcked(t *testing.T) {
	app := &replayAwareFakeApplication{
		sessionAwareFakeApplication: &sessionAwareFakeApplication{fakeApplication: newFakeApplication()},
		droppedSeq:                  2,
	}
	renderer := newAppliedRenderer(2)
	bridge := startReplayBridge(t, app, renderer)

	if app.replayRequestCount() == 0 {
		t.Fatal("Bridge must subscribe with a replay window (C4)")
	}
	for index := 1; index <= 3; index++ {
		app.hub.Publish(application.EventSnapshotChanged, uint64(index), "", nil)
	}
	awaitWatermark(t, app.currentSubscription(), 3)
	// 同步点选"事件"而不是"水位"：水位只证明板侧分配过 3，不证明投递腿把 3 送到
	// 了渲染层。等到渲染层真的应用过 3，再让回执停在 1——"2 丢了、3 到过但没回执"
	// 这个局面才是这条用例要断言的前提，且它不依赖任何墙钟。
	renderer.awaitCount(t, 3, 1)

	// 渲染层只应用到 1：2 在链路里丢了，3 虽然到了但它没有回执过。
	bridge.AckEvents(1)
	renderer.awaitCount(t, 2, 1)
	// 水位不再推进时重复重推是幂等的，但必须封顶（eventResendMaxTries）。
	if err := renderer.pollUntil(func() bool { return renderer.count(2) >= eventResendMaxTries }); err != nil {
		t.Logf("resend settled before the cap: count(2)=%d", renderer.count(2))
	}
	if got := renderer.count(2); got > eventResendMaxTries {
		t.Fatalf("delivery_seq 2 resent %d times, want <= %d (resend cap)", got, eventResendMaxTries)
	}
	if got := renderer.kindCount(application.EventResyncRequired); got != 0 {
		t.Fatalf("covered gap must not force resync, got %d resync events", got)
	}

	// 过期回执必须被忽略：水位只允许单调推进，否则会把已确认的区间再判成缺口。
	bridge.AckEvents(1)
	bridge.AckEvents(0)
	bridge.mu.Lock()
	acked := bridge.ackedSeq
	bridge.mu.Unlock()
	if acked != 1 {
		t.Fatalf("acked watermark = %d after stale acks, want 1", acked)
	}
}

// TestBridgeFallsBackToResyncWhenWindowEvicted 覆盖补不齐的分支：落后事件已滑出
// 重放窗口时，Bridge 不得对补不回来的区间无限重推，而要投递一条带当前水位的
// resync.required，让渲染层整份重拉并把水位抬到该处。
func TestBridgeFallsBackToResyncWhenWindowEvicted(t *testing.T) {
	app := &replayAwareFakeApplication{
		sessionAwareFakeApplication: &sessionAwareFakeApplication{fakeApplication: newFakeApplication()},
		replayLimit:                 2,
	}
	renderer := newAppliedRenderer(0)
	bridge := startReplayBridge(t, app, renderer)

	for index := 1; index <= 6; index++ {
		app.hub.Publish(application.EventSnapshotChanged, uint64(index), "", nil)
	}
	awaitWatermark(t, app.currentSubscription(), 6)
	// 同步点：等投递腿把 6 条都送到渲染层（水位只证明板侧分配过 6，不证明投递腿
	// 走完了）。这一步是事件同步，不是"睡一会儿再赌"——丢信号的间歇红正是出在
	// "还没来得及送到就回执"这种时序假设上。
	renderer.awaitCount(t, 6, 1)

	bridge.AckEvents(1)
	renderer.awaitKind(t, application.EventResyncRequired, 1)
	// 止损：水位不再推进时重推必须封顶，不能对补不回来的区间无限投递。
	if got := renderer.kindCount(application.EventResyncRequired); got > eventResendMaxTries {
		t.Fatalf("resync events = %d, want <= %d (resend cap)", got, eventResendMaxTries)
	}
}

// TestBridgeRelayGenerationSupersedesStaleRelay 验证 resubscribe 换代语义：
// 换代后旧 relay 的代际立即失效（不再投递已取出的余量事件），新 relay 成为
// 唯一投递者。旧订阅余量事件不得在新订阅的权威基线之后再到达渲染层——
// 它是“切换后跨会话迟到事件污染新订阅水位”的源头之一；渲染层对残留迟到
// 事件另有幂等容忍（见 session-switch-stale-event.test.mjs）。
func TestBridgeRelayGenerationSupersedesStaleRelay(t *testing.T) {
	app := &replayAwareFakeApplication{
		sessionAwareFakeApplication: &sessionAwareFakeApplication{fakeApplication: newFakeApplication()},
	}
	renderer := newAppliedRenderer(0)
	bridge := startReplayBridge(t, app, renderer)

	bridge.mu.Lock()
	gen1 := bridge.relayGen
	bridge.mu.Unlock()
	if gen1 == 0 || !bridge.relayIsCurrent(gen1) {
		t.Fatalf("initial relay generation = %d, want current", gen1)
	}

	// 换代（模拟一次视图切换后的 resubscribe）。
	bridge.resubscribe()
	bridge.mu.Lock()
	gen2 := bridge.relayGen
	bridge.mu.Unlock()
	if gen2 != gen1+1 {
		t.Fatalf("relay generation after resubscribe = %d, want %d", gen2, gen1+1)
	}
	if bridge.relayIsCurrent(gen1) {
		t.Fatal("stale relay generation must not be current after resubscribe")
	}
	if !bridge.relayIsCurrent(gen2) {
		t.Fatal("new relay generation must be current after resubscribe")
	}

	// 新 relay 正常投递（换代不丢事件能力，序号从 1 重计）。
	app.hub.Publish(application.EventSnapshotChanged, 1, "", nil)
	awaitWatermark(t, app.currentSubscription(), 1)
	renderer.awaitCount(t, 1, 1)
}

// TestBridgeReplayEventsRequiresRunningRelay 确认未启动时补取显式不可用：
// 渲染层拿 covered=false 就会走权威快照重拉，而不是误以为"没有缺口"。
func TestBridgeReplayEventsRequiresRunningRelay(t *testing.T) {
	app := &replayAwareFakeApplication{
		sessionAwareFakeApplication: &sessionAwareFakeApplication{fakeApplication: newFakeApplication()},
	}
	bridge, err := NewBridge(app.deps(), Options{})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	if replay := bridge.ReplayEvents(0); replay.Covered {
		t.Fatalf("ReplayEvents before Start = %#v, want covered=false", replay)
	}
	if app.replayRequestCount() != 0 {
		t.Fatalf("Start must not run before it is called, replay requests = %d", app.replayRequestCount())
	}
}

// TestFrameStreamCursorIsReadableWhileEventsFlow 是"游标并发读写"的回归用例：
// frameViewStream 的 lastSeq/lastSessionID 由 pump goroutine 写，却由
// catchUpRenderer / AckEvents 在别的 goroutine 读。判定靠 race detector（-race 下
// 无锁实现直接报 DATA RACE，见 view_stream.go 的 cursorMu 注释），不靠墙钟；
// 这里的 5s 只是"事件没到"的看门狗。
func TestFrameStreamCursorIsReadableWhileEventsFlow(t *testing.T) {
	app := &replayAwareFakeApplication{
		sessionAwareFakeApplication: &sessionAwareFakeApplication{fakeApplication: newFakeApplication()},
	}
	stream, err := openFrameViewStream(context.Background(), app.deps().Observations, "", 8, 0)
	if err != nil {
		t.Fatalf("openFrameViewStream: %v", err)
	}
	t.Cleanup(stream.Close)

	// 一边投递一边按 Bridge 的两处读法读游标（catchUpRenderer / AckEvents）。
	stop := make(chan struct{})
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		for {
			select {
			case <-stop:
				return
			default:
			}
			stream.Watermark()
			stream.Ack(1)
		}
	}()

	for index := 1; index <= 6; index++ {
		app.hub.Publish(application.EventSnapshotChanged, uint64(index), "", nil)
	}
	received := 0
	for received < 6 {
		select {
		case _, ok := <-stream.Events():
			if !ok {
				t.Fatalf("frame stream closed after %d events", received)
			}
			received++
		case <-time.After(5 * time.Second):
			t.Fatalf("frame stream delivered %d events, want 6", received)
		}
	}
	close(stop)
	<-readerDone

	if got := stream.Watermark(); got != 6 {
		t.Fatalf("stream watermark = %d, want 6 (six frames handed to the renderer)", got)
	}
}
