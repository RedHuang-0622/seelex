package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 wi-p3-backpressure 的判据（实施规格 §4 P3）：
//
//	1) 一个观察者不读且管道缓冲写满 → hub 在写超时上界内断开它（不永久阻塞）  TestStalledObserverIsDisconnectedByWriteTimeout
//	2) 同一时段另一个观察者的事件一条不少、延迟无可测抬升                    TestStalledObserverDoesNotDelayOtherObservers
//	3) 被断开者重注册 + from_cursor → 能补齐（或明确 gap），不卡住            TestStalledObserverReconnectsFromCursor
//	4) 二轮超限关掉实时流后，驱动重注册能继续（从 from_cursor 补齐）           TestTerminalGapThenReregisterReplays
//	5) Shutdown 时写超时的连接全部干净退出（无协程泄漏）                      TestShutdownStopsStalledWriteCleanly
//
// 判据全部打在**真管道**上：把管道缓冲（64KB）真的写满，而不是 mock 一个不读的
// io.Writer——"写会不会阻塞"是内核行为，mock 测不出来。

// stalledPayloadBytes 是一条事件 payload 的量级：只要**远大于** 64KB 管道缓冲，
// 一条就能把不读的观察者堵死（不必靠"发很多条刚好凑满"这种脆弱构造）。
//
// 刻意不取 1MiB：`json.Marshal` 对 `json.RawMessage` 要逐字节压缩，`-race` 下 1MiB
// 的一帧光编码就要 ~1s，会把判据的时间读数搅浑（而"堵住"只需要 >64KB）。
const stalledPayloadBytes = 256 << 10

// newPushHarnessWithWriteTimeout 装配带写超时的推送面（0 = 默认 5s）。
//
// 服务端日志收进 `syncBuffer`：超时不仅要落 `PushWriteFailure`，还要**真的写日志**
// （判据 4 的"不得静默吞掉"对两者都成立）。
func newPushHarnessWithWriteTimeout(t *testing.T, writeTimeout time.Duration) *harness {
	t.Helper()
	leases := apphub.NewMemoryLeases()
	leases.Now = func() time.Time { return fixedNow }
	push := apphub.NewFanout(apphub.FanoutOptions{Now: func() time.Time { return fixedNow }})
	logs := &syncBuffer{}
	h := newHarnessWithOptions(t, Options{
		Index:        apphub.NewMemoryIndex(),
		Leases:       leases,
		Push:         push,
		WriteTimeout: writeTimeout,
		Out:          logs,
	})
	h.logs = logs
	return h
}

// syncBuffer 是并发安全的日志缓冲（服务端从推送协程写，测试在读）。
type syncBuffer struct {
	mu    sync.Mutex
	lines []string
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	b.lines = append(b.lines, string(p))
	b.mu.Unlock()
	return len(p), nil
}

func (b *syncBuffer) contains(parts ...string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, line := range b.lines {
		matched := true
		for _, part := range parts {
			if !strings.Contains(line, part) {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Join(b.lines, "")
}

// publishBlobEvent 让宿主侧落一条**大**事件（seq 由扇出器分配）。
func publishBlobEvent(t *testing.T, push *apphub.Fanout, n int) apphub.Event {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"n": n, "blob": strings.Repeat("x", stalledPayloadBytes)})
	if err != nil {
		t.Fatalf("编大 payload: %v", err)
	}
	event, err := push.Publish(context.Background(), apphub.Event{
		SessionID: pushSession, Kind: apphub.PushKindEvent, Payload: payload,
	})
	if err != nil {
		t.Fatalf("Publish(blob n=%d): %v", n, err)
	}
	return event
}

// waitObserverCountWithin 等到观察者表落到期望条数（返回实际耗时）。
func waitObserverCountWithin(t *testing.T, push *apphub.Fanout, want int, budget time.Duration) time.Duration {
	t.Helper()
	start := time.Now()
	deadline := start.Add(budget)
	var last int
	for time.Now().Before(deadline) {
		last = push.ObserverCount(context.Background())
		if last == want {
			return time.Since(start)
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("观察者表在 %s 内没有落到 %d（实得 %d）：写超时必须能摘掉不读的观察者", budget, want, last)
	return time.Since(start)
}

// readAllUntilClosed 把这条连接读到 EOF/错误为止（证明对端真的断了）。
func readAllUntilClosed(t *testing.T, c *client, budget time.Duration) error {
	t.Helper()
	if setter, ok := c.conn.(interface{ SetReadDeadline(time.Time) error }); ok {
		_ = setter.SetReadDeadline(time.Now().Add(budget))
	}
	buffer := make([]byte, 32*1024)
	deadline := time.Now().Add(budget)
	for time.Now().Before(deadline) {
		if _, err := c.conn.Read(buffer); err != nil {
			return err
		}
	}
	return errors.New("读完预算内连接仍未关闭")
}

// TestStalledObserverIsDisconnectedByWriteTimeout 是判据 1：
// 一个观察者不读 → 管道缓冲被一条大事件写满 → hub 在 5s 内断开它（不能永久阻塞）。
func TestStalledObserverIsDisconnectedByWriteTimeout(t *testing.T) {
	// 0 = 默认上界（5s）：判据要打在**默认配置**上，而不是测试自己挑的数字上。
	h := newPushHarnessWithWriteTimeout(t, 0)
	if h.server.opts.WriteTimeout != DefaultWriteTimeout {
		t.Fatalf("默认写超时=%s want %s", h.server.opts.WriteTimeout, DefaultWriteTimeout)
	}
	stalled := h.dialAndHello()
	// hello 必须自报上界：一块板"有没有写超时"是运维面的一眼事实。
	if features := decodeResult[helloResult](t, stalled.helloReply).Features; features["write_timeout"] != DefaultWriteTimeout.String() {
		t.Fatalf("hello.features.write_timeout=%q want %s", features["write_timeout"], DefaultWriteTimeout)
	}
	// 队列容量给足：让"堵"发生在**管道**上，而不是扇出队列提前丢包。
	registerOverPipe(t, stalled, "obs-stalled", 1024, 0)
	// 故意不读：synced 之后这条 1MiB 事件会把 64KB 管道缓冲写满。

	start := time.Now()
	publishBlobEvent(t, h.push, 1)
	elapsed := waitObserverCountWithin(t, h.push, 0, DefaultWriteTimeout+3*time.Second)
	t.Logf("判据 1：管道写满后 %s 被断开（Publish 起算 %s，上界 %s）",
		elapsed.Round(time.Millisecond), time.Since(start).Round(time.Millisecond), DefaultWriteTimeout)
	if elapsed > DefaultWriteTimeout+time.Second {
		t.Fatalf("断开耗时 %s 超出上界 %s + 1s", elapsed, DefaultWriteTimeout)
	}

	// 记录必须留下：静默吞掉"这一帧没送达"等于让驱动以为一切正常。
	failures := h.server.PushWriteFailures()
	if len(failures) != 1 {
		t.Fatalf("写超时记录 %d 条 want 1（不得静默吞掉）: %s", len(failures), mustJSON(failures))
	}
	failure := failures[0]
	if failure.ObserverID != "obs-stalled" {
		t.Fatalf("写超时记录 observer_id=%q want obs-stalled", failure.ObserverID)
	}
	if failure.Method != contracthub.MethodEvent || failure.SessionID != pushSession || failure.Seq != 1 {
		t.Fatalf("写超时记录指向的帧不对: %s", mustJSON(failure))
	}
	if failure.Timeout != DefaultWriteTimeout {
		t.Fatalf("记录里的上界=%s want %s", failure.Timeout, DefaultWriteTimeout)
	}
	if failure.Elapsed < DefaultWriteTimeout/2 {
		t.Fatalf("记录耗时 %s 远小于上界：可能不是「写阻塞到超时」，而是别的原因断的", failure.Elapsed)
	}

	// 连接必须真被关掉（不是只从观察者表里摘掉）：读到底会拿到 EOF/断管道。
	if err := readAllUntilClosed(t, stalled, 5*time.Second); err != nil {
		if !errors.Is(err, io.EOF) && !strings.Contains(strings.ToLower(err.Error()), "pipe") {
			t.Fatalf("期望连接已关闭（EOF/断管道），实得: %v", err)
		}
		t.Logf("判据 1：连接已断（%v）", err)
	}
	// 日志也要有一条（不能只有内存记录）：日志里的人话是运维唯一的现场。
	if !h.logs.contains("observer=obs-stalled", "超时") {
		t.Fatalf("写超时必须留日志，实得日志：\n%s", h.logs.String())
	}
	t.Logf("判据 1：日志 = %s", strings.TrimSpace(h.logs.String()))
}

// TestNotePushWriteTimeoutRecordsGapFrames 断言「gap 帧自己也写不出去」这一支也留痕。
//
// 为什么单独测：gap 是"我丢了什么"的最后一条消息。它自己写不出去时如果只断连，
// 驱动就永远不知道丢了哪一段——所以必须落记录 + 写日志，而不是静默消失。
func TestNotePushWriteTimeoutRecordsGapFrames(t *testing.T) {
	h := newPushHarnessWithWriteTimeout(t, time.Second)
	h.server.notePushWriteTimeout("obs-gap", apphub.PushFrame{
		Method: contracthub.MethodGap,
		Params: apphub.GapParams{
			SessionID: pushSession, FromSeq: 7, ToSeq: 9, Dropped: 3,
			Reason: apphub.GapReasonQueueFull, Resync: apphub.ResyncReconnect,
		},
	}, 900*time.Millisecond, context.DeadlineExceeded)

	failures := h.server.PushWriteFailures()
	if len(failures) != 1 {
		t.Fatalf("gap 写超时记录 %d 条 want 1", len(failures))
	}
	if failures[0].Method != contracthub.MethodGap || failures[0].SessionID != pushSession || failures[0].Seq != 9 {
		t.Fatalf("gap 写超时记录不对: %s", mustJSON(failures[0]))
	}
	if !h.logs.contains("写 gap 超时") {
		t.Fatalf("gap 写超时必须留日志，实得：\n%s", h.logs.String())
	}
}

// TestStalledObserverDoesNotDelayOtherObservers 是判据 2：
// 一个观察者的写卡在管道里时，另一个观察者的事件**一条不少**、延迟无可测抬升。
func TestStalledObserverDoesNotDelayOtherObservers(t *testing.T) {
	const (
		total = 20
		// 上界给到 60s：本判据要的是「邻居卡死期间 healthy 不受影响」，
		// 所以整条用例里 stalled 都必须**一直**卡着（而不是中途被超时摘掉）。
		writeWindow = 60 * time.Second
	)
	h := newPushHarnessWithWriteTimeout(t, writeWindow)

	// 先量一组基线：只有 healthy 一个观察者时的逐条延迟。
	baseline := h.dialAndHello()
	registerOverPipe(t, baseline, "obs-baseline", 1024, 0)
	mustSynced(t, readPush(t, baseline, contracthub.MethodSynced))
	baselineLatency := make([]time.Duration, 0, total)
	for n := 1; n <= total; n++ {
		sent := time.Now()
		publishEvent(t, h.push, n)
		if params := mustEvent(t, readPush(t, baseline, contracthub.MethodEvent)); params.Seq != uint64(n) {
			t.Fatalf("基线 event.seq=%d want %d", params.Seq, n)
		}
		baselineLatency = append(baselineLatency, time.Since(sent))
	}
	baselineMax := maxDuration(baselineLatency)
	baseline.close()
	waitObserverCount(t, h.push, 0)

	// 正式场景：stalled 不读、healthy 照读。
	stalled := h.dialAndHello()
	healthy := h.dialAndHello()
	registerOverPipe(t, stalled, "obs-stalled", 1024, 0)
	registerOverPipe(t, healthy, "obs-healthy", 1024, 0)
	mustSynced(t, readPush(t, healthy, contracthub.MethodSynced))

	stallStart := time.Now()
	blob := publishBlobEvent(t, h.push, 100) // 把 stalled 的 64KB 管道写满
	// healthy 也要收这条（它读得动）：先收掉，确认大帧没把它挡住。
	if params := mustEvent(t, readPush(t, healthy, contracthub.MethodEvent)); params.Seq != blob.Seq {
		t.Fatalf("healthy 大帧 event.seq=%d want %d", params.Seq, blob.Seq)
	}
	// 给 stalled 的推送循环一点时间进入阻塞写（它一定在写这条大帧）。
	time.Sleep(150 * time.Millisecond)

	published := make([]time.Time, 0, total)
	stalledLatency := make([]time.Duration, 0, total)
	for n := 0; n < total; n++ {
		sent := time.Now()
		published = append(published, sent)
		publishEvent(t, h.push, 200+n)
	}
	for index := 0; index < total; index++ {
		params := mustEvent(t, readPush(t, healthy, contracthub.MethodEvent))
		if want := blob.Seq + uint64(index) + 1; params.Seq != want {
			t.Fatalf("healthy 第 %d 条 event.seq=%d want %d（一条不少且保序）", index, params.Seq, want)
		}
		stalledLatency = append(stalledLatency, time.Since(published[index]))
		if testing.Verbose() {
			t.Logf("  healthy event seq=%d 延迟=%s", params.Seq, time.Since(published[index]).Round(time.Microsecond))
		}
	}
	consumeElapsed := time.Since(published[0])
	// 读完全部 20 条的那一刻，卡死的那个观察者**还在**（它的写还没到上界）：
	// 这是"两个观察者的流互不等待"的直接证据。
	if count := h.push.ObserverCount(context.Background()); count != 2 {
		t.Fatalf("healthy 读完全部事件时观察者表=%d want 2（stalled 应当仍在阻塞中，否则隔离判据没测到东西）", count)
	}
	withStallMax := maxDuration(stalledLatency)
	t.Logf("判据 2：healthy 逐条延迟 基线 max=%s / 有卡死邻居时 max=%s median=%s；"+
		"同期 stalled 的写一直阻塞在管道上（窗口 %s，healthy 收完 %d 条只用 %s；此时距它开始阻塞已 %s）",
		baselineMax.Round(time.Microsecond), withStallMax.Round(time.Microsecond),
		medianDuration(stalledLatency).Round(time.Microsecond), writeWindow, total,
		consumeElapsed.Round(time.Millisecond), time.Since(stallStart).Round(time.Millisecond))
	if consumeElapsed >= writeWindow {
		t.Fatalf("healthy 收完 %d 条用了 %s，已经越过 stalled 的写超时窗口 %s——隔离判据失效",
			total, consumeElapsed, writeWindow)
	}
	if withStallMax > baselineMax+200*time.Millisecond {
		t.Fatalf("邻居卡死时 healthy 的最大延迟 %s 比基线 %s 抬升超过 200ms",
			withStallMax, baselineMax)
	}
	if withStallMax > 500*time.Millisecond {
		t.Fatalf("邻居卡死时 healthy 的最大延迟 %s：已经可测地变慢了", withStallMax)
	}

	// stalled 的流一直卡着（上界 60s，本用例不会走到）：它不会自己摘掉，
	// 由 Cleanup 的 Shutdown 收尾——这本身就是"卡死驱动不拖垮 hub"的一部分。
	if failures := h.server.PushWriteFailures(); len(failures) != 0 {
		t.Fatalf("本用例不该有写超时记录（上界 %s 远大于用例时长）: %s",
			writeWindow, mustJSON(failures))
	}
}

// TestStalledObserverReconnectsFromCursor 是判据 3：
// 被写超时断开的观察者，带 from_cursor 重注册能补齐（replay），且不卡住。
func TestStalledObserverReconnectsFromCursor(t *testing.T) {
	const writeTimeout = 1500 * time.Millisecond
	h := newPushHarnessWithWriteTimeout(t, writeTimeout)

	first := h.dialAndHello()
	registerOverPipe(t, first, "obs-first", 1024, 0)
	mustSynced(t, readPush(t, first, contracthub.MethodSynced))
	// 先正常收 3 条并 ack（游标是重连补播的起点）。
	for n := 1; n <= 3; n++ {
		publishEvent(t, h.push, n)
		if params := mustEvent(t, readPush(t, first, contracthub.MethodEvent)); params.Seq != uint64(n) {
			t.Fatalf("断线前 event.seq=%d want %d", params.Seq, n)
		}
	}
	ack := decodeResult[observerAckResult](t, first.mustRequest(contracthub.MethodObserverAck,
		map[string]any{"observer_id": "obs-first", "cursors": map[string]uint64{pushSession: 3}}))
	if ack.Cursors[pushSession] != 3 {
		t.Fatalf("ack 后游标=%d want 3", ack.Cursors[pushSession])
	}

	// 一条大事件把不读的连接堵死 → 写超时 → 断开。
	publishBlobEvent(t, h.push, 4)
	gone := waitObserverCountWithin(t, h.push, 0, writeTimeout+3*time.Second)
	t.Logf("判据 3：观察者在 %s 后被断开", gone.Round(time.Millisecond))

	// 断线期间又来了两条：重连时按 from_cursor=3 补齐 4..6。
	publishEvent(t, h.push, 5)
	publishEvent(t, h.push, 6)

	second := h.dialAndHello()
	start := time.Now()
	registerOverPipe(t, second, "obs-back", 8, 3)
	replay := mustReplay(t, readPush(t, second, contracthub.MethodReplay))
	if replay.SessionID != pushSession || replay.FromSeq != 4 || replay.ToSeq != 6 || replay.Count != 3 {
		t.Fatalf("重连补播应覆盖 4..6：%s", mustJSON(replay))
	}
	if len(replay.Events) != 3 || replay.Events[0].Seq != 4 || replay.Events[2].Seq != 6 {
		t.Fatalf("补播内容不对: %s", mustJSON(replay.Events))
	}
	if replay.Truncated {
		t.Fatalf("重播环没有截断，truncated 不该为 true")
	}
	synced := mustSynced(t, readPush(t, second, contracthub.MethodSynced))
	if synced.Cursors[pushSession] != 6 {
		t.Fatalf("synced.cursors=%d want 6", synced.Cursors[pushSession])
	}
	// 补齐之后实时流继续：seq 7 一条不落。
	publishEvent(t, h.push, 7)
	if params := mustEvent(t, readPush(t, second, contracthub.MethodEvent)); params.Seq != 7 {
		t.Fatalf("重连后实时 event.seq=%d want 7", params.Seq)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("重连补齐耗时 %s：被断开的观察者重注册不得卡住", elapsed)
	}
}

// TestTerminalGapThenReregisterReplays 是判据 4：
// 连续二轮超限 → 关掉实时流（terminal gap）→ 同一条连接**重注册**仍能继续，
// 从 from_cursor 补齐（不是"这条连接作废"）。
func TestTerminalGapThenReregisterReplays(t *testing.T) {
	h := newPushHarness(t)
	c := h.dialAndHello()
	registerOverPipe(t, c, "obs-terminal", 1, 0)

	// 判据的前提是"溢出必然发生"。早先这里是"容量 1 且先不读 → 必然溢出"，但那句话
	// 不成立：小帧会被 64KB 管道直接吸掉，推送循环跟得上就根本不溢出 —— 这条用例因此
	// 在空载复跑里会红（`-race -count=10` 老代码 4/10 红；与本轮两处竞态无关，是判据
	// 自身靠调度运气）。
	//
	// 现在先把管道堵死再谈溢出：seq 1 是一条 1MiB 事件，客户端故意不读（64KB 管道装
	// 不下），推送循环必然**卡在那次写上**。此后：
	//   seq 2 → 队列空，入队（容量 1）——它是"已入队那条"，关流之前会照常送出；
	//   seq 3 → 队列满，第一次超限 → gap{3..3, dropped=1}；
	//   seq 4 → 屏障在，按再一次超限计 → gap{3..4, dropped=2} 且 terminal（关实时流）；
	//   seq 5/6 → 流已 closing，不再入队也不再计数。
	// 于是"写卡住"这件事是结构性的，不靠 publish 与推送循环谁先跑。
	const total = 6
	publishBlobEvent(t, h.push, 1)
	// 等推送循环真的把 seq 1 取走并卡在那次写上：客户端此刻还没开始读，卡住是必然的，
	// 这段等待只覆盖"协程被调度到"这一步（不是拿 sleep 冒充判据）。
	time.Sleep(150 * time.Millisecond)
	for n := 2; n <= total; n++ {
		publishEvent(t, h.push, n)
	}

	// 事后才读：synced → event(1) → event(2)（已入队那条）→ gap(3..4, terminal)。
	synced := mustSynced(t, readPush(t, c, contracthub.MethodSynced))
	if len(synced.Cursors) != 0 {
		t.Fatalf("注册时还没有事件，synced.cursors 应为空: %s", mustJSON(synced))
	}
	for want := uint64(1); want <= 2; want++ {
		if params := mustEvent(t, readPush(t, c, contracthub.MethodEvent)); params.Seq != want {
			t.Fatalf("gap 之前应先送出已入队的那几条 event.seq=%d want %d", params.Seq, want)
		}
	}
	gap := mustGap(t, readPush(t, c, contracthub.MethodGap))
	if !gap.Terminal {
		t.Fatalf("第二轮超限必须关实时流：gap=%s", mustJSON(gap))
	}
	if gap.Reason != apphub.GapReasonQueueFull || gap.FromSeq != 3 || gap.ToSeq != 4 || gap.Dropped != 2 {
		t.Fatalf("terminal gap 的区间不对（队列满在 seq 3，第二轮超限在 seq 4，之后的 seq 不再进这条流）: %s", mustJSON(gap))
	}
	t.Logf("判据 4：terminal gap=%s", mustJSON(gap))

	// 流已关闭：观察者表归零，且这条连接上**可以**再注册（不是"连接作废"）。
	waitObserverCount(t, h.push, 0)
	registerOverPipe(t, c, "obs-terminal-2", 8, 1)
	// 关流只影响**这条实时流**，事件仍在重播环里：from_cursor=1 补齐 2..6。
	replay := mustReplay(t, readPush(t, c, contracthub.MethodReplay))
	if replay.FromSeq != 2 || replay.ToSeq != total || replay.Count != total-1 {
		t.Fatalf("重注册后应补齐 2..%d：%s", total, mustJSON(replay))
	}
	synced = mustSynced(t, readPush(t, c, contracthub.MethodSynced))
	if synced.Cursors[pushSession] != total {
		t.Fatalf("重注册 synced.cursors=%d want %d", synced.Cursors[pushSession], total)
	}
	publishEvent(t, h.push, 7)
	if params := mustEvent(t, readPush(t, c, contracthub.MethodEvent)); params.Seq != 7 {
		t.Fatalf("重注册后实时 event.seq=%d want 7", params.Seq)
	}
}

// TestShutdownStopsStalledWriteCleanly 是判据 5：
// Shutdown 时那条卡在写上的连接也必须干净退出——写超时是兜底，不是唯一出口。
func TestShutdownStopsStalledWriteCleanly(t *testing.T) {
	baseline := runtime.NumGoroutine()
	// 上界故意给到 30s：Shutdown 要是等上界到期，这条用例就会超时——
	// 也就是"关连接能打断挂起写"必须成立。
	h := newPushHarnessWithWriteTimeout(t, 30*time.Second)
	stalled := h.dialAndHello()
	registerOverPipe(t, stalled, "obs-stalled", 1024, 0)
	publishBlobEvent(t, h.push, 1)
	time.Sleep(200 * time.Millisecond) // 让写真的阻塞在管道上

	start := time.Now()
	if err := h.server.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	elapsed := time.Since(start)
	t.Logf("判据 5：Shutdown 在 %s 内收完（写超时上界 %s，说明关连接打断了挂起写，而不是等上界到期）",
		elapsed.Round(10*time.Microsecond), h.server.opts.WriteTimeout)
	if elapsed > 5*time.Second {
		t.Fatalf("Shutdown 用了 %s：写超时连接没有干净退出", elapsed)
	}
	select {
	case err := <-h.done:
		if err != nil {
			t.Fatalf("Serve 在 Close 后返回错误: %v", err)
		}
		h.done <- err // 让 Cleanup 里的读取仍然成立（Close/Serve 都幂等）
	case <-time.After(5 * time.Second):
		t.Fatalf("Serve 未在 Close 后退出")
	}
	if count := h.push.ObserverCount(context.Background()); count != 0 {
		t.Fatalf("Shutdown 后观察者表=%d want 0", count)
	}
	waitGoroutines(t, baseline+2)
}

// maxDuration / medianDuration 是判据 2 的读数小工具（延迟分布只需要这两个数）。
func maxDuration(values []time.Duration) time.Duration {
	var max time.Duration
	for _, value := range values {
		if value > max {
			max = value
		}
	}
	return max
}

func medianDuration(values []time.Duration) time.Duration {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]time.Duration(nil), values...)
	for i := 1; i < len(sorted); i++ {
		for j := i; j > 0 && sorted[j] < sorted[j-1]; j-- {
			sorted[j], sorted[j-1] = sorted[j-1], sorted[j]
		}
	}
	return sorted[len(sorted)/2]
}
