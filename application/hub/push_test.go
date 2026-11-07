package hub_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 推送面（wi-p1-push）判据。这里的每一条都对应实施规格 §1 D15 的一句承诺，
// 断言刻意逐条做（seq 逐条、gap 字段逐个），不只对条数。

const pushTestSession = "sess-1"

func newFanout(replayCap int) *apphub.Fanout {
	return apphub.NewFanout(apphub.FanoutOptions{
		ReplayCap: replayCap,
		Now:       func() time.Time { return at(0) },
	})
}

func registerObserver(t *testing.T, f *apphub.Fanout, observation contracthub.Observation) *apphub.Subscription {
	t.Helper()
	sub, err := f.Register(context.Background(), observation)
	if err != nil {
		t.Fatalf("Register(%s) 失败：%v", observation.ObserverID, err)
	}
	return sub
}

func nextFrame(t *testing.T, sub *apphub.Subscription) apphub.PushFrame {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	frame, err := sub.Next(ctx)
	if err != nil {
		t.Fatalf("%s Next 失败：%v", sub.ObserverID(), err)
	}
	return frame
}

// drainSynced 断言注册后的第一帧是 synced（无 from_cursor 时直接 synced）。
func drainSynced(t *testing.T, sub *apphub.Subscription) apphub.SyncedParams {
	t.Helper()
	frame := nextFrame(t, sub)
	if frame.Method != contracthub.MethodSynced {
		t.Fatalf("%s 首帧 = %s，期望 synced", sub.ObserverID(), frame.Method)
	}
	synced, ok := frame.Params.(apphub.SyncedParams)
	if !ok {
		t.Fatalf("%s synced 参数类型 = %T", sub.ObserverID(), frame.Params)
	}
	return synced
}

func mustEvent(t *testing.T, frame apphub.PushFrame) apphub.EventParams {
	t.Helper()
	if frame.Method != contracthub.MethodEvent {
		t.Fatalf("帧方法 = %s，期望 event", frame.Method)
	}
	params, ok := frame.Params.(apphub.EventParams)
	if !ok {
		t.Fatalf("event 参数类型 = %T", frame.Params)
	}
	return params
}

func mustGap(t *testing.T, frame apphub.PushFrame) apphub.GapParams {
	t.Helper()
	if frame.Method != contracthub.MethodGap {
		t.Fatalf("帧方法 = %s，期望 gap", frame.Method)
	}
	params, ok := frame.Params.(apphub.GapParams)
	if !ok {
		t.Fatalf("gap 参数类型 = %T", frame.Params)
	}
	return params
}

func publish(t *testing.T, f *apphub.Fanout, sequence, count int) []uint64 {
	t.Helper()
	seqs := make([]uint64, 0, count)
	for i := 0; i < count; i++ {
		event, err := f.Publish(context.Background(), apphub.Event{
			SessionID: pushTestSession,
			Kind:      apphub.PushKindEvent,
			Payload:   json.RawMessage(fmt.Sprintf(`{"n":%d}`, sequence+i)),
		})
		if err != nil {
			t.Fatalf("Publish 失败：%v", err)
		}
		seqs = append(seqs, event.Seq)
	}
	return seqs
}

// 判据 1：两个观察者同观察一会话 → 各自收到的 seq 连续且一致（逐条）。
func TestFanoutTwoObserversSameSessionContiguousSeq(t *testing.T) {
	f := newFanout(64)
	ctx := context.Background()

	observation := func(id string) contracthub.Observation {
		return contracthub.Observation{
			ObserverID: id,
			DriverID:   "gui",
			Kind:       "gui",
			Kinds:      []string{apphub.PushKindEvent},
			Filter:     contracthub.ObservationFilter{SessionIDs: []string{pushTestSession}},
			QueueCap:   16,
		}
	}
	first := registerObserver(t, f, observation("obs-a"))
	second := registerObserver(t, f, observation("obs-b"))
	drainSynced(t, first)
	drainSynced(t, second)

	// 订阅范围外的会话不得投递（filter 泄漏会立刻打乱后面的 seq 断言）。
	if _, err := f.Publish(ctx, apphub.Event{
		SessionID: "sess-other",
		Kind:      apphub.PushKindEvent,
		Payload:   json.RawMessage(`{"outside":true}`),
	}); err != nil {
		t.Fatalf("Publish(sess-other) 失败：%v", err)
	}

	want := publish(t, f, 1, 5)
	if fmt.Sprint(want) != "[1 2 3 4 5]" {
		t.Fatalf("扇出分配 seq = %v，期望 [1 2 3 4 5]", want)
	}

	for _, sub := range []*apphub.Subscription{first, second} {
		for index := 1; index <= 5; index++ {
			params := mustEvent(t, nextFrame(t, sub))
			if params.SessionID != pushTestSession {
				t.Fatalf("%s 收到会话 %q（订阅范围外的会话被投递了）", sub.ObserverID(), params.SessionID)
			}
			if params.Seq != uint64(index) {
				t.Fatalf("%s 第 %d 条 seq = %d（必须逐条连续且从 1 开始）", sub.ObserverID(), index, params.Seq)
			}
			if wantPayload := fmt.Sprintf(`{"n":%d}`, index); string(params.Payload) != wantPayload {
				t.Fatalf("%s 第 %d 条 payload = %s，期望 %s", sub.ObserverID(), index, params.Payload, wantPayload)
			}
		}
	}

	// 各自独立游标：Ack 只影响自己；乱序旧 ack 不得回退。
	if _, err := f.Ack(ctx, "obs-a", map[string]uint64{pushTestSession: 3}); err != nil {
		t.Fatalf("Ack 失败：%v", err)
	}
	if _, err := f.Ack(ctx, "obs-a", map[string]uint64{pushTestSession: 1}); err != nil {
		t.Fatalf("Ack 失败：%v", err)
	}
	a, _ := f.Get(ctx, "obs-a")
	b, _ := f.Get(ctx, "obs-b")
	if a.Cursors[pushTestSession] != 3 {
		t.Fatalf("obs-a 游标 = %d，期望 3（Ack 只准前进）", a.Cursors[pushTestSession])
	}
	if seq, ok := b.Cursors[pushTestSession]; ok && seq != 0 {
		t.Fatalf("obs-b 游标 = %d，期望未受影响（0/缺省）", seq)
	}
}

// 判据 2：把某观察者卡住（不读）→ 它收到 gap(queue_full)，其间事件一条不少地给另一观察者。
func TestFanoutSlowObserverGetsQueueFullGap(t *testing.T) {
	f := newFanout(64)
	ctx := context.Background()

	slow := registerObserver(t, f, contracthub.Observation{
		ObserverID: "obs-slow", DriverID: "tui", Kind: "tui",
		Kinds: []string{apphub.PushKindEvent}, QueueCap: 2,
	})
	fast := registerObserver(t, f, contracthub.Observation{
		ObserverID: "obs-fast", DriverID: "gui", Kind: "gui",
		Kinds: []string{apphub.PushKindEvent}, QueueCap: 16,
	})
	drainSynced(t, slow)
	drainSynced(t, fast)

	// slow 只读前两条就停手：队列被占满，第三条只能丢。
	publish(t, f, 1, 3)

	slowFirst := mustEvent(t, nextFrame(t, slow))
	slowSecond := mustEvent(t, nextFrame(t, slow))
	if slowFirst.Seq != 1 || slowSecond.Seq != 2 {
		t.Fatalf("slow 前两条 seq = %d,%d，期望 1,2", slowFirst.Seq, slowSecond.Seq)
	}
	if _, err := f.Ack(ctx, "obs-slow", map[string]uint64{pushTestSession: 2}); err != nil {
		t.Fatalf("Ack 失败：%v", err)
	}

	// fast 期间一条不丢：seq 1,2,3 逐条到位，之后还能继续收。
	for index := 1; index <= 3; index++ {
		params := mustEvent(t, nextFrame(t, fast))
		if params.Seq != uint64(index) {
			t.Fatalf("fast 第 %d 条 seq = %d（慢观察者不得拖累另一路）", index, params.Seq)
		}
	}

	gap := mustGap(t, nextFrame(t, slow))
	if gap.SessionID != pushTestSession || gap.FromSeq != 3 || gap.ToSeq != 3 || gap.Dropped != 1 {
		t.Fatalf("gap = %+v，期望 sess-1 丢 [3,3] 共 1 条（丢最新，不是丢最旧）", gap)
	}
	if gap.Reason != apphub.GapReasonQueueFull || gap.Resync != apphub.ResyncReconnect {
		t.Fatalf("gap.reason/resync = %q/%q", gap.Reason, gap.Resync)
	}
	if gap.Cursor != 2 {
		t.Fatalf("gap.cursor = %d，期望 2（驱动据此带 from_cursor 重连）", gap.Cursor)
	}
	if gap.Terminal {
		t.Fatalf("第一轮超限不该关流：%+v", gap)
	}

	// gap 的线上字段形状（对驱动的承诺，逐个字段钉住）。
	shape := encodeGapFrame(t, gap)
	for _, key := range []string{"session_id", "from_seq", "to_seq", "dropped", "cursor", "reason", "resync"} {
		if _, ok := shape[key]; !ok {
			t.Fatalf("gap 缺字段 %q：%v", key, shape)
		}
	}
	if _, ok := shape["terminal"]; ok {
		t.Fatalf("terminal=false 不应出现在线上（omitempty）：%v", shape)
	}

	// 补上被丢的第 4 条：gap 之后队列恢复可用（这里先补发一条验证能继续）。
	publish(t, f, 4, 1)
	if params := mustEvent(t, nextFrame(t, slow)); params.Seq != 4 {
		t.Fatalf("gap 之后 slow 的 seq = %d，期望 4", params.Seq)
	}
	if params := mustEvent(t, nextFrame(t, fast)); params.Seq != 4 {
		t.Fatalf("fast 的 seq = %d，期望 4", params.Seq)
	}
}

// encodeGapFrame 走一遍真实的协议编码（EncodeFrame → DecodeFrame），钉住线上字段形状。
func encodeGapFrame(t *testing.T, gap apphub.GapParams) map[string]any {
	t.Helper()
	frame, err := apphub.PushFrame{Method: contracthub.MethodGap, Params: gap}.ContractFrame("p1")
	if err != nil {
		t.Fatalf("gap 帧编码失败：%v", err)
	}
	encoded, err := contracthub.EncodeFrame(frame)
	if err != nil {
		t.Fatalf("EncodeFrame 失败：%v", err)
	}
	decoded, err := contracthub.DecodeFrame(encoded)
	if err != nil {
		t.Fatalf("DecodeFrame 失败：%v", err)
	}
	var shape map[string]any
	if err := json.Unmarshal(decoded.Params, &shape); err != nil {
		t.Fatalf("gap params 解码失败：%v", err)
	}
	return shape
}

// 判据 2 的收尾：连续两轮超限 → terminal gap + 自动注销（要求重注册）。
func TestFanoutSecondOverflowClosesStream(t *testing.T) {
	f := newFanout(64)
	ctx := context.Background()
	sub := registerObserver(t, f, contracthub.Observation{
		ObserverID: "obs-stuck", DriverID: "bot", Kind: "bot",
		Kinds: []string{apphub.PushKindEvent}, QueueCap: 1,
	})
	drainSynced(t, sub)

	publish(t, f, 1, 3) // 第 1 条入队；第 2 条第一轮超限；第 3 条第二轮超限 → terminal

	if params := mustEvent(t, nextFrame(t, sub)); params.Seq != 1 {
		t.Fatalf("队内 seq = %d，期望 1", params.Seq)
	}
	gap := mustGap(t, nextFrame(t, sub))
	if gap.FromSeq != 2 || gap.ToSeq != 3 || gap.Dropped != 2 {
		t.Fatalf("terminal gap = %+v，期望丢 [2,3] 共 2 条", gap)
	}
	if !gap.Terminal {
		t.Fatalf("连续第二轮超限必须 terminal=true：%+v", gap)
	}
	if _, err := sub.Next(context.Background()); !errors.Is(err, apphub.ErrObserverClosed) {
		t.Fatalf("terminal gap 之后 Next = %v，期望 ErrObserverClosed", err)
	}
	if count := f.ObserverCount(ctx); count != 0 {
		t.Fatalf("关流后观察者表长度 = %d，期望 0", count)
	}
}

// 判据 3：from_cursor=5 重连 → replay（从 6 开始）→ synced，且 1–5 不重复投递。
func TestFanoutReconnectFromCursorReplaysThenSynced(t *testing.T) {
	f := newFanout(64)
	ctx := context.Background()

	// 先有一次连接：读两条就断（模拟"读了一点就断线"）。
	first := registerObserver(t, f, contracthub.Observation{
		ObserverID: "obs-1", DriverID: "gui", Kind: "gui",
		Kinds: []string{apphub.PushKindEvent}, QueueCap: 16,
	})
	drainSynced(t, first)
	publish(t, f, 1, 6)
	if params := mustEvent(t, nextFrame(t, first)); params.Seq != 1 {
		t.Fatalf("断线前 seq = %d，期望 1", params.Seq)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("Close 失败：%v", err)
	}
	if count := f.ObserverCount(ctx); count != 0 {
		t.Fatalf("断开后观察者表长度 = %d，期望 0", count)
	}

	// 重连：带着 from_cursor=5（1–5 已确认）。
	reconnected := registerObserver(t, f, contracthub.Observation{
		ObserverID: "obs-2", DriverID: "gui", Kind: "gui",
		Kinds:      []string{apphub.PushKindEvent},
		Filter:     contracthub.ObservationFilter{SessionIDs: []string{pushTestSession}},
		QueueCap:   16,
		FromCursor: 5,
	})

	replayFrame := nextFrame(t, reconnected)
	if replayFrame.Method != contracthub.MethodReplay {
		t.Fatalf("重连首帧 = %s，期望 replay", replayFrame.Method)
	}
	replay, ok := replayFrame.Params.(apphub.ReplayParams)
	if !ok {
		t.Fatalf("replay 参数类型 = %T", replayFrame.Params)
	}
	if replay.SessionID != pushTestSession || replay.FromSeq != 6 || replay.ToSeq != 6 || replay.Count != 1 {
		t.Fatalf("replay = %+v，期望 sess-1 从 6 补到 6 共 1 条", replay)
	}
	if len(replay.Events) != 1 || replay.Events[0].Seq != 6 {
		t.Fatalf("replay.events = %+v，期望只有 seq=6", replay.Events)
	}

	synced := nextFrame(t, reconnected)
	if synced.Method != contracthub.MethodSynced {
		t.Fatalf("replay 之后 = %s，期望 synced", synced.Method)
	}
	syncedParams := synced.Params.(apphub.SyncedParams)
	if syncedParams.Cursors[pushTestSession] != 6 {
		t.Fatalf("synced.cursors = %v，期望 sess-1 → 6", syncedParams.Cursors)
	}

	// 实时流接着走：seq 7，且全程没有 1–5 的任何一条被重复投递。
	publish(t, f, 7, 1)
	if params := mustEvent(t, nextFrame(t, reconnected)); params.Seq != 7 {
		t.Fatalf("重连后的实时 seq = %d，期望 7", params.Seq)
	}
}

// 重播环滚过 from_cursor：必须显式 gap(replay_truncated)，不得假装补全。
func TestFanoutReplayTruncatedEmitsGap(t *testing.T) {
	f := newFanout(4)
	publish(t, f, 1, 10) // 环里只剩 7..10

	sub := registerObserver(t, f, contracthub.Observation{
		ObserverID: "obs-late", DriverID: "tui", Kind: "tui",
		Kinds: []string{apphub.PushKindEvent}, QueueCap: 16,
		FromCursor: 1,
	})
	gap := mustGap(t, nextFrame(t, sub))
	if gap.Reason != apphub.GapReasonReplayTruncated || gap.FromSeq != 2 || gap.ToSeq != 6 || gap.Dropped != 5 {
		t.Fatalf("truncated gap = %+v，期望丢 [2,6] 共 5 条", gap)
	}
	replay := nextFrame(t, sub)
	params, ok := replay.Params.(apphub.ReplayParams)
	if !ok || replay.Method != contracthub.MethodReplay {
		t.Fatalf("truncated gap 之后 = %s/%T，期望 replay", replay.Method, replay.Params)
	}
	if !params.Truncated || params.FromSeq != 7 || params.ToSeq != 10 || params.Count != 4 {
		t.Fatalf("replay = %+v，期望 7..10 共 4 条且 Truncated=true", params)
	}
	if synced := nextFrame(t, sub); synced.Method != contracthub.MethodSynced {
		t.Fatalf("replay 之后 = %s，期望 synced", synced.Method)
	}
}

// 判据 4：断开即注销，观察者表归零；无残留 goroutine（推送面不起后台协程）。
func TestFanoutUnregisterClearsTableAndGoroutines(t *testing.T) {
	f := newFanout(16)
	ctx := context.Background()

	runtime.GC()
	before := runtime.NumGoroutine()

	for index := 0; index < 50; index++ {
		observation := contracthub.Observation{
			ObserverID: fmt.Sprintf("obs-%02d", index),
			DriverID:   "gui",
			Kind:       "gui",
			QueueCap:   4,
		}
		sub := registerObserver(t, f, observation)
		drainSynced(t, sub)
		if index%2 == 0 {
			publish(t, f, index, 1)
		}
		if err := sub.Close(); err != nil {
			t.Fatalf("Close 失败：%v", err)
		}
		if _, err := sub.Next(ctx); !errors.Is(err, apphub.ErrObserverClosed) {
			t.Fatalf("Close 之后 Next = %v，期望 ErrObserverClosed", err)
		}
		if err := sub.Close(); err != nil {
			t.Fatalf("重复 Close 必须幂等：%v", err)
		}
	}

	if count := f.ObserverCount(ctx); count != 0 {
		t.Fatalf("观察者表残留 %d 条，期望 0", count)
	}
	time.Sleep(20 * time.Millisecond)
	after := runtime.NumGoroutine()
	if after > before+2 {
		t.Fatalf("goroutine 数 %d → %d：推送面不得留下后台协程", before, after)
	}
}

// 按会话保序在并发 Publish 下也不能破：seq 分配与入队同一临界区。
func TestFanoutConcurrentPublishKeepsPerSessionOrder(t *testing.T) {
	f := newFanout(64)
	sub := registerObserver(t, f, contracthub.Observation{
		ObserverID: "obs-order", DriverID: "gui", Kind: "gui",
		Kinds: []string{apphub.PushKindEvent}, QueueCap: 256,
	})
	drainSynced(t, sub)

	const writers, perWriter = 4, 25
	var wg sync.WaitGroup
	for writer := 0; writer < writers; writer++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				if _, err := f.Publish(context.Background(), apphub.Event{
					SessionID: pushTestSession,
					Kind:      apphub.PushKindEvent,
					Payload:   json.RawMessage(fmt.Sprintf(`{"w":%d,"i":%d}`, index, i)),
				}); err != nil {
					t.Errorf("Publish 失败：%v", err)
					return
				}
			}
		}(writer)
	}
	wg.Wait()

	for index := 1; index <= writers*perWriter; index++ {
		params := mustEvent(t, nextFrame(t, sub))
		if params.Seq != uint64(index) {
			t.Fatalf("并发 Publish 后第 %d 条 seq = %d（每会话必须单调无洞）", index, params.Seq)
		}
	}
	if last := f.LastSeq(pushTestSession); last != writers*perWriter {
		t.Fatalf("LastSeq = %d，期望 %d", last, writers*perWriter)
	}
}

// 观察者自行填 seq 会被拒绝：seq 的唯一来源是扇出器。
func TestFanoutRejectsCallerAssignSeq(t *testing.T) {
	f := newFanout(8)
	_, err := f.Publish(context.Background(), apphub.Event{
		SessionID: pushTestSession,
		Kind:      apphub.PushKindEvent,
		Seq:       7,
	})
	if !errors.Is(err, apphub.ErrEventSeqAssigned) {
		t.Fatalf("Publish(seq=7) = %v，期望 ErrEventSeqAssigned", err)
	}
	if _, err := f.Publish(context.Background(), apphub.Event{
		SessionID: pushTestSession,
		Kind:      "turn.delta",
	}); !errors.Is(err, apphub.ErrUnknownPushKind) {
		t.Fatalf("Publish(未知 kind) = %v，期望 ErrUnknownPushKind", err)
	}
}

// 判据（B1）：重连补播必须按**每会话**游标各补各的缺口，不得共用一个全局
// from_cursor。场景：一个观察者同看两个会话，确认进度不同（sess-1→4，
// sess-2→1）；重连后 sess-1 补 5、sess-2 补 2–3，互不串扰。
func TestFanoutReconnectPerSessionCursorsReplayEachSession(t *testing.T) {
	f := newFanout(64)
	ctx := context.Background()

	publishSession := func(sessionID string, count int) {
		t.Helper()
		for i := 0; i < count; i++ {
			if _, err := f.Publish(context.Background(), apphub.Event{
				SessionID: sessionID,
				Kind:      apphub.PushKindEvent,
				Payload:   json.RawMessage(fmt.Sprintf(`{"s":%q,"n":%d}`, sessionID, i)),
			}); err != nil {
				t.Fatalf("Publish(%s) 失败：%v", sessionID, err)
			}
		}
	}

	first := registerObserver(t, f, contracthub.Observation{
		ObserverID: "obs-1", DriverID: "gui", Kind: "gui",
		Kinds: []string{apphub.PushKindEvent}, QueueCap: 16,
	})
	drainSynced(t, first)
	publishSession(pushTestSession, 5)
	publishSession("sess-2", 3)
	// 消费完两个会话的全部实时事件（5 + 3 条），确认进度不同后断开。
	for i := 0; i < 8; i++ {
		if params := mustEvent(t, nextFrame(t, first)); params.Seq == 0 {
			t.Fatalf("实时事件 seq = 0")
		}
	}
	if _, err := f.Ack(ctx, "obs-1", map[string]uint64{pushTestSession: 4, "sess-2": 1}); err != nil {
		t.Fatalf("Ack 失败：%v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("Close 失败：%v", err)
	}

	// 重连：不带全局 FromCursor，只带每会话游标（新驱动形状）。
	reconnected := registerObserver(t, f, contracthub.Observation{
		ObserverID: "obs-2", DriverID: "gui", Kind: "gui",
		Kinds: []string{apphub.PushKindEvent}, QueueCap: 16,
		Cursors: map[string]uint64{pushTestSession: 4, "sess-2": 1},
	})

	replay := func(wantSession string, wantFrom, wantTo uint64, wantCount int) {
		t.Helper()
		frame := nextFrame(t, reconnected)
		if frame.Method != contracthub.MethodReplay {
			t.Fatalf("%s 重连帧 = %s，期望 replay(%s)", wantSession, frame.Method, wantSession)
		}
		params, ok := frame.Params.(apphub.ReplayParams)
		if !ok {
			t.Fatalf("replay 参数类型 = %T", frame.Params)
		}
		if params.SessionID != wantSession || params.FromSeq != wantFrom ||
			params.ToSeq != wantTo || params.Count != wantCount {
			t.Fatalf("replay = %+v，期望 %s 从 %d 补到 %d 共 %d 条",
				params, wantSession, wantFrom, wantTo, wantCount)
		}
	}
	replay(pushTestSession, 5, 5, 1) // sess-1 只缺 5
	replay("sess-2", 2, 3, 2)        // sess-2 缺 2–3

	synced := nextFrame(t, reconnected)
	if synced.Method != contracthub.MethodSynced {
		t.Fatalf("replay 之后 = %s，期望 synced", synced.Method)
	}
	cursors := synced.Params.(apphub.SyncedParams).Cursors
	if cursors[pushTestSession] != 5 || cursors["sess-2"] != 3 {
		t.Fatalf("synced.cursors = %v，期望 sess-1→5、sess-2→3", cursors)
	}
	if count := f.ObserverCount(ctx); count != 1 {
		t.Fatalf("观察者表长度 = %d，期望 1", count)
	}
}
