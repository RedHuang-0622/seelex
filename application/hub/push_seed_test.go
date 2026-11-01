package hub_test

import (
	"testing"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 推送 seq 的**重启续起**判据（wi-p3-reindex 的推送半边）。
//
// 缺陷原形：Fanout 的每会话 seq 只活在本进程内存里，hub 冷启动后从 1 重新
// 编号，而观察者手里的游标仍停在上一次的最大 seq —— 按 (session_id,seq) 去重
// 的实现会把重启后的新事件当成旧事件丢掉。修法是启动时把起点抬到盘上最大值。

// TestFanoutSeedSeqContinuesAfterRestart —— 判据 2 的推送半边：
// 灌入 7 之后分配的第一个 seq 严格大于 7，且只抬不降。
func TestFanoutSeedSeqContinuesAfterRestart(t *testing.T) {
	f := newFanout(0)
	f.SeedSeq(pushTestSession, 7)
	if got := f.LastSeq(pushTestSession); got != 7 {
		t.Fatalf("SeedSeq 之后 LastSeq=%d want 7", got)
	}
	seqs := publish(t, f, 0, 3)
	for index, want := range []uint64{8, 9, 10} {
		if seqs[index] != want {
			t.Fatalf("第 %d 条 seq=%d want %d（必须严格接在盘上最大值之后）", index, seqs[index], want)
		}
	}
	// 只抬不降：再灌一个更小的值不许把编号拨回去（拨回去 = 复用已发出的号）。
	f.SeedSeq(pushTestSession, 3)
	seqs = publish(t, f, 3, 1)
	if seqs[0] != 11 {
		t.Fatalf("较小 SeedSeq 之后 seq=%d want 11（SeedSeq 只抬不降）", seqs[0])
	}
	// 0 是无信息，不许覆盖起点。
	f.SeedSeq(pushTestSession, 0)
	seqs = publish(t, f, 4, 1)
	if seqs[0] != 12 {
		t.Fatalf("SeedSeq(0) 之后 seq=%d want 12", seqs[0])
	}
	t.Logf("seq 时间线: 盘上 7 → 推送 8/9/10/11/12")
}

// TestFanoutFromCursorAfterRestartGetsOnlyNewEvents —— 判据 3 的推送半边：
// 观察者按 from_cursor=重启前最大值重连 → 只收新事件，不重复旧事件。
func TestFanoutFromCursorAfterRestartGetsOnlyNewEvents(t *testing.T) {
	f := newFanout(0)
	f.SeedSeq(pushTestSession, 7) // 模拟冷启动从盘上读回 7

	sub := registerObserver(t, f, contracthub.Observation{
		ObserverID: "obs-after-restart",
		DriverID:   "test",
		Kind:       "tui",
		Filter:     contracthub.ObservationFilter{SessionIDs: []string{pushTestSession}},
		QueueCap:   8,
		FromCursor: 7,
	})
	defer func() { _ = sub.Close() }()

	synced := drainSynced(t, sub)
	if got := synced.Cursors[pushTestSession]; got != 7 {
		t.Fatalf("synced.cursors=%d want 7（游标停在声明的 from_cursor）", got)
	}

	// 重启后没有可补的历史：要么没有 replay，要么为空——总之不许把 1..7 再吐一遍。
	seqs := publish(t, f, 0, 2)
	for index, want := range []uint64{8, 9} {
		frame := nextFrame(t, sub)
		if frame.Method == contracthub.MethodReplay {
			t.Fatalf("重启后收到了 replay：重播环里没有历史，不许伪造旧事件")
		}
		event := mustEvent(t, frame)
		if event.Seq != want || event.Seq != seqs[index] {
			t.Fatalf("第 %d 条收到的 seq=%d want %d（事件序 %d）", index, event.Seq, want, seqs[index])
		}
	}
	// 最后一帧就是 9：队列里没有旧事件（不需要超时等待，直接看 LastSeq 与已收齐）。
	if last := f.LastSeq(pushTestSession); last != 9 {
		t.Fatalf("LastSeq=%d want 9", last)
	}
	t.Logf("重连观察者收到的 seq: 8, 9（无 1..7 重复）")
}

// TestFanoutSeedSeqDoesNotFabricateReplay —— 灌入起点不许被当成"有历史可补"：
// 观察者带 from_cursor=0 注册时也不该收到凭空造出来的 replay。
func TestFanoutSeedSeqDoesNotFabricateReplay(t *testing.T) {
	f := newFanout(0)
	f.SeedSeq(pushTestSession, 42)
	sub := registerObserver(t, f, contracthub.Observation{
		ObserverID: "obs-fresh",
		DriverID:   "test",
		Kind:       "tui",
		Filter:     contracthub.ObservationFilter{SessionIDs: []string{pushTestSession}},
		QueueCap:   4,
	})
	defer func() { _ = sub.Close() }()
	// 注册之后再发一条：synced 先出线（注册那一刻的边界），然后是这一条。
	seqs := publish(t, f, 0, 1)
	synced := drainSynced(t, sub)
	if got := synced.Cursors[pushTestSession]; got != 0 {
		t.Fatalf("新观察者 synced.cursors=%d want 0（没声明游标就不许替它假定）", got)
	}
	event := mustEvent(t, nextFrame(t, sub))
	if event.Seq != 43 || event.Seq != seqs[0] {
		t.Fatalf("首条 seq=%d want 43（事件序 %d）", event.Seq, seqs[0])
	}
}
