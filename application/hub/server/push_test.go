package server

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 wi-p1-push-rpc 的判据：**逐条断言真管道上的帧**，不是断言 Go 方法返回。
//
// 判据与测试的对应关系（实施规格 §4 P1 / 本轮工作项 1–5）：
//  1. 两连接同会话 → 两边都收到 seq 1..5         TestObserverPushTwoConnectionsSameSessionContiguousSeq
//  2. 一个连接不读 → 它收 gap(queue_full)，另一个不受影响  TestObserverPushSlowObserverSeesQueueFullGapOnly
//  3. 断开后 from_cursor=5 重连 → replay→synced→实时 7    TestObserverReconnectFromCursorReplaysThenSynced
//  4. 连接关闭/Shutdown 后订阅表归零、推送协程退出        TestObserverPushConnectionCloseAndShutdownLeaveNothing
//  5. observer.* 不再回 METHOD_NOT_IMPLEMENTED           TestObserverPushMethodsAreImplemented
//  6. ack 只前进 + 不允许推进别人的观察者                 TestObserverAckOnlyMovesForwardAndStaysOwned

const pushSession = "sess-1"

// newPushHarness 装配带推送面的服务端：扇出器与时钟都固定在测试口径上。
func newPushHarness(t *testing.T) *harness {
	t.Helper()
	leases := apphub.NewMemoryLeases()
	leases.Now = func() time.Time { return fixedNow }
	push := apphub.NewFanout(apphub.FanoutOptions{Now: func() time.Time { return fixedNow }})
	return newHarnessWithPush(t, apphub.NewMemoryIndex(), leases, func() time.Time { return fixedNow }, push)
}

// registerOverPipe 经真管道注册观察者（订阅范围只含一个会话，便于逐条断言）。
func registerOverPipe(t *testing.T, c *client, observerID string, queueCap int, fromCursor uint64) observerRegisterResult {
	t.Helper()
	params := map[string]any{
		"observer_id": observerID,
		"driver_id":   "test-driver",
		"kind":        "tui",
		"filter":      map[string]any{"session_ids": []string{pushSession}},
		"queue_cap":   queueCap,
	}
	if fromCursor > 0 {
		params["from_cursor"] = fromCursor
	}
	result := decodeResult[observerRegisterResult](t, c.mustRequest(contracthub.MethodObserverRegister, params))
	if !result.Registered || result.ObserverID != observerID {
		t.Fatalf("observer.register 回执: %s", mustJSON(result))
	}
	if result.QueueCap != queueCap {
		t.Fatalf("observer.register queue_cap=%d want %d（必须回带真实生效的容量）", result.QueueCap, queueCap)
	}
	return result
}

// publishEvent 让宿主侧"落一条事件"：seq 由扇出器分配（调用方不许自己填）。
func publishEvent(t *testing.T, push *apphub.Fanout, n int) apphub.Event {
	t.Helper()
	payload, err := json.Marshal(map[string]int{"n": n})
	if err != nil {
		t.Fatalf("编 payload: %v", err)
	}
	event, err := push.Publish(context.Background(), apphub.Event{
		SessionID: pushSession,
		Kind:      apphub.PushKindEvent, Payload: payload,
	})
	if err != nil {
		t.Fatalf("Publish(n=%d): %v", n, err)
	}
	return event
}

// readPush 读一条推送帧，并断言它就是期望的方法（顺带把"回执串味"挡在门外）。
func readPush(t *testing.T, c *client, method string) contracthub.Frame {
	t.Helper()
	frame := c.read()
	if frame.Method != method {
		t.Fatalf("期望推送 %s，实得 method=%q error=%s", method, frame.Method, frame.Error)
	}
	return frame
}

func mustEvent(t *testing.T, frame contracthub.Frame) apphub.EventParams {
	t.Helper()
	var params apphub.EventParams
	if err := frame.DecodeParams(&params); err != nil {
		t.Fatalf("解 event 帧: %v", err)
	}
	return params
}

func mustSynced(t *testing.T, frame contracthub.Frame) apphub.SyncedParams {
	t.Helper()
	var params apphub.SyncedParams
	if err := frame.DecodeParams(&params); err != nil {
		t.Fatalf("解 synced 帧: %v", err)
	}
	return params
}

func mustReplay(t *testing.T, frame contracthub.Frame) apphub.ReplayParams {
	t.Helper()
	var params apphub.ReplayParams
	if err := frame.DecodeParams(&params); err != nil {
		t.Fatalf("解 replay 帧: %v", err)
	}
	return params
}

func mustGap(t *testing.T, frame contracthub.Frame) apphub.GapParams {
	t.Helper()
	var params apphub.GapParams
	if err := frame.DecodeParams(&params); err != nil {
		t.Fatalf("解 gap 帧: %v", err)
	}
	return params
}

// nextFrameWithin 读下一帧，超时/断开返回错误而不是 Fatal（"读到为止"的循环要用它）。
func nextFrameWithin(c *client, budget time.Duration) (contracthub.Frame, error) {
	type outcome struct {
		frame contracthub.Frame
		err   error
	}
	results := make(chan outcome, 1)
	go func() {
		frame, err := c.reader.ReadFrame()
		results <- outcome{frame, err}
	}()
	select {
	case result := <-results:
		return result.frame, result.err
	case <-time.After(budget):
		return contracthub.Frame{}, fmt.Errorf("读帧超时 %s", budget)
	}
}

// waitObserverCount 等观察者表落到期望条数（连接收尾是异步的，但"最终必须归零"）。
func waitObserverCount(t *testing.T, push *apphub.Fanout, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var last int
	for time.Now().Before(deadline) {
		last = push.ObserverCount(context.Background())
		if last == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("观察者表 count=%d，期望 %d（连接关闭必须 Close 订阅，不得残留）", last, want)
}

// waitGoroutines 等 goroutine 数回落到上限以内（推送循环退出是异步的）。
func waitGoroutines(t *testing.T, limit int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	last := runtime.NumGoroutine()
	for time.Now().Before(deadline) {
		last = runtime.NumGoroutine()
		if last <= limit {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("推送协程未退出：goroutine=%d，上限 %d（订阅/循环泄漏）", last, limit)
}

// TestObserverPushTwoConnectionsSameSessionContiguousSeq 是判据 1：
// 两条真连接同时注册同一会话，两边都收到 seq 1..5，逐条断言（不是只断"有包"）。
func TestObserverPushTwoConnectionsSameSessionContiguousSeq(t *testing.T) {
	h := newPushHarness(t)
	first := h.dialAndHello()
	second := h.dialAndHello()

	registerOverPipe(t, first, "obs-first", 64, 0)
	// 注册后的第一帧必是 synced（此时还没有任何会话 → cursors 为空）。
	if synced := mustSynced(t, readPush(t, first, contracthub.MethodSynced)); len(synced.Sessions) != 0 {
		t.Fatalf("首帧 synced=%s（注册时还没有会话事件，不该有游标）", mustJSON(synced))
	}
	registerOverPipe(t, second, "obs-second", 64, 0)
	mustSynced(t, readPush(t, second, contracthub.MethodSynced))

	for n := 1; n <= 5; n++ {
		if seq := publishEvent(t, h.push, n).Seq; seq != uint64(n) {
			t.Fatalf("Publish 分配 seq=%d want %d", seq, n)
		}
	}

	for index, observer := range []*client{first, second} {
		for want := uint64(1); want <= 5; want++ {
			params := mustEvent(t, readPush(t, observer, contracthub.MethodEvent))
			if params.SessionID != pushSession {
				t.Fatalf("observer#%d event.session_id=%q want %q", index, params.SessionID, pushSession)
			}
			if params.Seq != want {
				t.Fatalf("observer#%d 第 %d 条 event.seq=%d want %d（逐条保序）", index, want, params.Seq, want)
			}
			var payload struct {
				N int `json:"n"`
			}
			if err := json.Unmarshal(params.Payload, &payload); err != nil {
				t.Fatalf("observer#%d event.payload 解不动: %v", index, err)
			}
			if payload.N != int(want) {
				t.Fatalf("observer#%d event.payload.n=%d want %d", index, payload.N, want)
			}
		}
	}
}

// TestObserverPushSlowObserverSeesQueueFullGapOnly 是判据 2：
// 一个连接**不消费**（队列容量 1）时它收到 gap(reason=queue_full)，
// 另一个连接照常逐条收齐——背压不许波及别人。
func TestObserverPushSlowObserverSeesQueueFullGapOnly(t *testing.T) {
	h := newPushHarness(t)
	slow := h.dialAndHello()
	healthy := h.dialAndHello()

	// slow：队列容量 1，且**故意不读**（synced 与事件都会堆在它的队列/管道里）。
	registerOverPipe(t, slow, "obs-slow", 1, 0)
	registerOverPipe(t, healthy, "obs-healthy", 64, 0)
	mustSynced(t, readPush(t, healthy, contracthub.MethodSynced))

	// 同一 goroutine 连续 Publish：slow 的队列（cap=1）留在满态 → 溢出必然发生，
	// 而 healthy 的循环照常消费。
	const total = 8
	for n := 1; n <= total; n++ {
		publishEvent(t, h.push, n)
	}

	for want := uint64(1); want <= total; want++ {
		if params := mustEvent(t, readPush(t, healthy, contracthub.MethodEvent)); params.Seq != want {
			t.Fatalf("healthy 连接 event.seq=%d want %d（慢观察者不该影响别人）", params.Seq, want)
		}
	}

	// slow 事后才读：synced → 若干 event → gap(queue_full)。gap 必须送到观察者，
	// 否则驱动只看到"帧变少了"，无从知道丢了哪一段、下一步怎么办。
	var (
		gap  *apphub.GapParams
		seen int
	)
	for seen = 0; seen < total+4 && gap == nil; seen++ {
		frame, err := nextFrameWithin(slow, 5*time.Second)
		if err != nil {
			t.Fatalf("slow 连接读帧: %v（已收 %d 帧，gap 仍未到达）", err, seen)
		}
		switch frame.Method {
		case contracthub.MethodSynced:
		case contracthub.MethodEvent:
			mustEvent(t, frame)
		case contracthub.MethodGap:
			params := mustGap(t, frame)
			gap = &params
		default:
			t.Fatalf("slow 连接收到意外帧 method=%q", frame.Method)
		}
	}
	if gap == nil {
		t.Fatalf("慢观察者没有收到 gap：队列满了必须显式告知丢了哪些 seq")
	}
	if gap.Reason != apphub.GapReasonQueueFull {
		t.Fatalf("gap.reason=%q want %q", gap.Reason, apphub.GapReasonQueueFull)
	}
	if gap.SessionID != pushSession || gap.FromSeq == 0 || gap.ToSeq < gap.FromSeq || gap.Dropped == 0 {
		t.Fatalf("gap 字段不完整: %s", mustJSON(gap))
	}
	if gap.Resync != apphub.ResyncReconnect {
		t.Fatalf("gap.resync=%q want %q（驱动据此带 from_cursor 重连）", gap.Resync, apphub.ResyncReconnect)
	}
	t.Logf("slow 观察者收到 gap: %s", mustJSON(gap))
}

// TestObserverReconnectFromCursorReplaysThenSynced 是判据 3：
// 断开后带 from_cursor=5 重连 → replay(6) → synced → 实时 7，且 1..5 不重复。
func TestObserverReconnectFromCursorReplaysThenSynced(t *testing.T) {
	h := newPushHarness(t)
	// 1..5 先落在重播环里（此时还没有观察者）。
	for n := 1; n <= 5; n++ {
		publishEvent(t, h.push, n)
	}

	first := h.dialAndHello()
	registerOverPipe(t, first, "obs-first", 8, 0)
	synced := mustSynced(t, readPush(t, first, contracthub.MethodSynced))
	if synced.Cursors[pushSession] != 0 {
		t.Fatalf("无 from_cursor 的注册不该补播：cursors=%s", mustJSON(synced.Cursors))
	}
	ack := decodeResult[observerAckResult](t, first.mustRequest(contracthub.MethodObserverAck,
		map[string]any{"observer_id": "obs-first", "cursors": map[string]uint64{pushSession: 5}}))
	if ack.Cursors[pushSession] != 5 {
		t.Fatalf("ack 后的游标=%d want 5", ack.Cursors[pushSession])
	}

	// 断开：订阅必须随之消失（否则重连补播会与幽灵观察者抢同一条流）。
	_ = first.conn.Close()
	waitObserverCount(t, h.push, 0)

	// 断线期间来了一条：重连时它必须出现在 replay 里（而 1..5 不许再出现）。
	publishEvent(t, h.push, 6)

	second := h.dialAndHello()
	registerOverPipe(t, second, "obs-second", 8, 5)
	replay := mustReplay(t, readPush(t, second, contracthub.MethodReplay))
	if replay.SessionID != pushSession || replay.FromSeq != 6 || replay.ToSeq != 6 || replay.Count != 1 {
		t.Fatalf("replay 应只补 seq 6：%s", mustJSON(replay))
	}
	if len(replay.Events) != 1 || replay.Events[0].Seq != 6 {
		t.Fatalf("replay.events=%s（1..5 不得重复投递）", mustJSON(replay.Events))
	}
	if replay.Truncated {
		t.Fatalf("重播环没截断，truncated 不该为 true")
	}
	synced = mustSynced(t, readPush(t, second, contracthub.MethodSynced))
	if synced.Cursors[pushSession] != 6 {
		t.Fatalf("synced.cursors=%d want 6（补播结束的位置）", synced.Cursors[pushSession])
	}

	// 补播结束后是实时流：下一条事件的 seq 必须是 7，且 1..5 一条都不再来。
	publishEvent(t, h.push, 7)
	event := mustEvent(t, readPush(t, second, contracthub.MethodEvent))
	if event.Seq != 7 {
		t.Fatalf("实时 event.seq=%d want 7", event.Seq)
	}
}

// TestObserverPushConnectionCloseAndShutdownLeaveNothing 是判据 4：
// 连接关闭后订阅表减少、Shutdown 后归零，且推送协程全部退出（goroutine 数对比）。
func TestObserverPushConnectionCloseAndShutdownLeaveNothing(t *testing.T) {
	h := newPushHarness(t)
	// 基线取在连线之前：每连接会多出"读循环 + 推送循环"两条协程。
	baseline := runtime.NumGoroutine()

	clients := make([]*client, 0, 3)
	for index := 0; index < 3; index++ {
		c := h.dialAndHello()
		registerOverPipe(t, c, fmt.Sprintf("obs-%d", index), 8, 0)
		mustSynced(t, readPush(t, c, contracthub.MethodSynced))
		clients = append(clients, c)
	}
	if count := h.push.ObserverCount(context.Background()); count != 3 {
		t.Fatalf("三条连接注册后观察者表=%d want 3", count)
	}

	// 关掉两条：对应的订阅必须被 Close（连接断开不关订阅 = 往没人读的队列里丢事件）。
	_ = clients[0].conn.Close()
	_ = clients[1].conn.Close()
	waitObserverCount(t, h.push, 1)

	// Shutdown：先停所有推送循环 → 再关监听端 → 关在途连接 → 等协程退出。
	if err := h.server.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := <-h.done; err != nil {
		t.Fatalf("Serve 在 Close 后返回错误: %v", err)
	} else {
		h.done <- err // 让 Cleanup 里的读取仍然成立（Close/Serve 都幂等）
	}
	if count := h.push.ObserverCount(context.Background()); count != 0 {
		t.Fatalf("Shutdown 后观察者表=%d want 0", count)
	}
	waitGoroutines(t, baseline+2)
}

// TestObserverPushMethodsAreImplemented 是判据 5：
// observer.* 在装配了扇出器的板上**不再**回 METHOD_NOT_IMPLEMENTED；
// 未装配的板仍然显式拒绝并说明缺什么（不得静默成功）。
func TestObserverPushMethodsAreImplemented(t *testing.T) {
	assembled := newPushHarness(t)
	c := assembled.dialAndHello()
	hello := decodeResult[helloResult](t, c.helloReply)
	implemented := make(map[string]bool, len(hello.Implemented))
	for _, method := range hello.Implemented {
		implemented[method] = true
	}
	for _, method := range []string{
		contracthub.MethodObserverRegister,
		contracthub.MethodObserverAck,
		contracthub.MethodObserverUnreg,
	} {
		if !implemented[method] {
			t.Fatalf("hello.implemented 缺 %s：%v", method, hello.Implemented)
		}
	}
	if hello.Features["push_assembled"] != "yes" {
		t.Fatalf("hello.features.push_assembled=%q want yes", hello.Features["push_assembled"])
	}
	// 参数错误 → BAD_FRAME，**不是** METHOD_NOT_IMPLEMENTED（对照判据）。
	expectCode(t, c.request(contracthub.MethodObserverRegister, map[string]any{}), LocalCodeBadFrame)

	// 未装配扇出器的板：显式拒绝 + remedy（装配缺陷不该被当成"重试也许就好了"）。
	plain := newHarness(t)
	pc := plain.dialAndHello()
	if features := decodeResult[helloResult](t, pc.helloReply).Features; features["push_assembled"] != "no" {
		t.Fatalf("未装配的板 features.push_assembled=%q want no", features["push_assembled"])
	}
	reply := pc.request(contracthub.MethodObserverRegister, map[string]any{
		"observer_id": "obs-x", "driver_id": "test-driver", "kind": "tui",
	})
	expectCode(t, reply, LocalCodeMethodNotImplemented)
	if reply.Error.Remedy == "" {
		t.Fatalf("METHOD_NOT_IMPLEMENTED 必须带 remedy")
	}
}

// TestObserverAckOnlyMovesForwardAndStaysOwned 是判据 6（工作项的 ack 条款）：
// 游标只前进；别人的观察者不能被这条连接推进；注销幂等且停循环。
func TestObserverAckOnlyMovesForwardAndStaysOwned(t *testing.T) {
	h := newPushHarness(t)
	owner := h.dialAndHello()
	registerOverPipe(t, owner, "obs-owner", 8, 0)
	mustSynced(t, readPush(t, owner, contracthub.MethodSynced))

	forward := decodeResult[observerAckResult](t, owner.mustRequest(contracthub.MethodObserverAck,
		map[string]any{"observer_id": "obs-owner", "cursors": map[string]uint64{pushSession: 5}}))
	if forward.Cursors[pushSession] != 5 {
		t.Fatalf("ack 5 之后 cursors=%d want 5", forward.Cursors[pushSession])
	}
	// 倒退的 ack 不得把游标拉回去（乱序到达的旧 ack 是常态）。
	backward := decodeResult[observerAckResult](t, owner.mustRequest(contracthub.MethodObserverAck,
		map[string]any{"observer_id": "obs-owner", "cursors": map[string]uint64{pushSession: 3}}))
	if backward.Cursors[pushSession] != 5 {
		t.Fatalf("ack 3 之后 cursors=%d want 5（只准前进）", backward.Cursors[pushSession])
	}

	// 另一条连接不许推进别人的观察者。
	other := h.dialAndHello()
	expectCode(t, other.request(contracthub.MethodObserverAck, map[string]any{
		"observer_id": "obs-owner", "cursors": map[string]uint64{pushSession: 9},
	}), LocalCodeObserverConflict)

	// 注销幂等：第一次真摘掉，第二次 already（两次都是成功回执，不静默）。
	first := decodeResult[observerUnregisterResult](t, owner.mustRequest(contracthub.MethodObserverUnreg,
		map[string]any{"observer_id": "obs-owner"}))
	if !first.Unregistered || first.Already {
		t.Fatalf("首次注销回执: %s", mustJSON(first))
	}
	second := decodeResult[observerUnregisterResult](t, owner.mustRequest(contracthub.MethodObserverUnreg,
		map[string]any{"observer_id": "obs-owner"}))
	if second.Unregistered || !second.Already {
		t.Fatalf("重复注销回执: %s", mustJSON(second))
	}
	if count := h.push.ObserverCount(context.Background()); count != 0 {
		t.Fatalf("注销后观察者表=%d want 0", count)
	}
	// 注销之后：事件不再从这条连接出来（读帧会超时，而不是收到 event）。
	publishEvent(t, h.push, 1)
	if frame, err := nextFrameWithin(owner, 300*time.Millisecond); err == nil {
		t.Fatalf("注销后仍收到帧 method=%q", frame.Method)
	}
}
