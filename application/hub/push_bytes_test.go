package hub_test

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func fixedSizePayload(size int, fill byte) json.RawMessage {
	return json.RawMessage(bytes.Repeat([]byte{fill}, size))
}

func newByteBudgetFanout(replayCap, replayBytesCap int) *apphub.Fanout {
	return apphub.NewFanout(apphub.FanoutOptions{
		ReplayCap:      replayCap,
		ReplayBytesCap: replayBytesCap,
		Now:            func() time.Time { return at(0) },
	})
}

func publishSized(t *testing.T, f *apphub.Fanout, sizes ...int) []uint64 {
	t.Helper()
	seqs := make([]uint64, 0, len(sizes))
	for i, size := range sizes {
		event, err := f.Publish(context.Background(), apphub.Event{
			SessionID: pushTestSession,
			Kind:      apphub.PushKindEvent,
			Payload:   fixedSizePayload(size, byte('a'+i%26)),
		})
		if err != nil {
			t.Fatalf("Publish(size=%d) 失败：%v", size, err)
		}
		seqs = append(seqs, event.Seq)
	}
	return seqs
}

func expectReplayFrame(t *testing.T, sub *apphub.Subscription, wantFrom, wantTo uint64, wantCount int, wantTruncated bool) apphub.ReplayParams {
	t.Helper()
	frame := nextFrame(t, sub)
	if frame.Method != contracthub.MethodReplay {
		t.Fatalf("帧方法 = %s，期望 replay", frame.Method)
	}
	params, ok := frame.Params.(apphub.ReplayParams)
	if !ok {
		t.Fatalf("replay 参数类型 = %T", frame.Params)
	}
	if params.SessionID != pushTestSession || params.FromSeq != wantFrom || params.ToSeq != wantTo || params.Count != wantCount {
		t.Fatalf("replay = %+v，期望 sess-1 从 %d 补到 %d 共 %d 条", params, wantFrom, wantTo, wantCount)
	}
	if params.Truncated != wantTruncated {
		t.Fatalf("replay.Truncated = %v，期望 %v", params.Truncated, wantTruncated)
	}
	if len(params.Events) != wantCount {
		t.Fatalf("replay.events 长度 = %d，期望 %d", len(params.Events), wantCount)
	}
	for i, ev := range params.Events {
		wantSeq := wantFrom + uint64(i)
		if ev.Seq != wantSeq {
			t.Fatalf("replay.events[%d].Seq = %d，期望 %d", i, ev.Seq, wantSeq)
		}
	}
	return params
}

// 判据：重播环同时受条数上限与 payload 总字节预算约束；超限按最旧淘汰，
// 后续重连仍复用 gap(replay_truncated) + ReplayParams.Truncated 语义（不新增丢失判据）。
func TestFanoutReplayRingByteBudgetEvictsOldest(t *testing.T) {
	f := newByteBudgetFanout(1024, 300)
	// 5 条各 100 字节：环内只能留 seq 3..5（300 字节）。
	seqs := publishSized(t, f, 100, 100, 100, 100, 100)
	if len(seqs) != 5 || seqs[0] != 1 || seqs[4] != 5 {
		t.Fatalf("seqs = %v，期望 [1 2 3 4 5]", seqs)
	}

	sub := registerObserver(t, f, contracthub.Observation{
		ObserverID: "obs-byte-budget", DriverID: "tui", Kind: "tui",
		Kinds: []string{apphub.PushKindEvent}, QueueCap: 16,
		FromCursor: 1,
	})
	gap := mustGap(t, nextFrame(t, sub))
	if gap.Reason != apphub.GapReasonReplayTruncated || gap.FromSeq != 2 || gap.ToSeq != 2 || gap.Dropped != 1 {
		t.Fatalf("truncated gap = %+v，期望 sess-1 丢 [2,2] 共 1 条", gap)
	}
	if gap.Resync != apphub.ResyncReplay {
		t.Fatalf("gap.resync = %q，期望 replay", gap.Resync)
	}
	replay := expectReplayFrame(t, sub, 3, 5, 3, true)
	if !bytes.Equal(replay.Events[0].Payload, fixedSizePayload(100, 'c')) {
		t.Fatalf("replay.events[0] payload 被改写：len=%d", len(replay.Events[0].Payload))
	}
	if synced := nextFrame(t, sub); synced.Method != contracthub.MethodSynced {
		t.Fatalf("replay 之后 = %s，期望 synced", synced.Method)
	}
}

// 条数上限仍独立生效：字节预算足够时按条数淘汰最旧。
func TestFanoutReplayRingCountAndByteCapsBothApply(t *testing.T) {
	f := newByteBudgetFanout(2, 1024)
	publishSized(t, f, 10, 10, 10, 10) // 环里只剩 seq 3..4

	sub := registerObserver(t, f, contracthub.Observation{
		ObserverID: "obs-count-cap", DriverID: "tui", Kind: "tui",
		Kinds: []string{apphub.PushKindEvent}, QueueCap: 16,
		FromCursor: 1,
	})
	gap := mustGap(t, nextFrame(t, sub))
	if gap.Reason != apphub.GapReasonReplayTruncated || gap.FromSeq != 2 || gap.ToSeq != 2 || gap.Dropped != 1 {
		t.Fatalf("truncated gap = %+v，期望丢 [2,2]", gap)
	}
	expectReplayFrame(t, sub, 3, 4, 2, true)
	if synced := nextFrame(t, sub); synced.Method != contracthub.MethodSynced {
		t.Fatalf("replay 之后 = %s，期望 synced", synced.Method)
	}
}

// 单条事件本身超过字节预算时仍保留最新一条（环不得变空导致最新 seq 静默丢失）；
// 下一条事件到来时再按最旧淘汰它。
func TestFanoutReplayRingKeepsNewestOversizedEvent(t *testing.T) {
	f := newByteBudgetFanout(1024, 50)
	// 两条 200 字节事件都各自超过 50 字节预算：环里必须保留最新一条 seq 2，
	// 而不是因为超预算把两条都丢掉（那会让最新 seq 在重播时静默丢失）。
	publishSized(t, f, 200)
	publishSized(t, f, 200)

	sub := registerObserver(t, f, contracthub.Observation{
		ObserverID: "obs-oversized", DriverID: "tui", Kind: "tui",
		Kinds: []string{apphub.PushKindEvent}, QueueCap: 16,
		FromCursor: 1,
	})
	// ring=[2]，oldest==cursor+1，不该有 gap；replay 恰好给出 seq 2。
	expectReplayFrame(t, sub, 2, 2, 1, false)
	if synced := nextFrame(t, sub); synced.Method != contracthub.MethodSynced {
		t.Fatalf("replay 之后 = %s，期望 synced", synced.Method)
	}
}

// 字节淘汰后 seq 仍单调、实时扇出与 ack 语义不变。
func TestFanoutReplayByteBudgetKeepsSeqMonotonicAndAck(t *testing.T) {
	f := newByteBudgetFanout(1024, 120)
	ctx := context.Background()

	sub := registerObserver(t, f, contracthub.Observation{
		ObserverID: "obs-live-seq", DriverID: "gui", Kind: "gui",
		Kinds: []string{apphub.PushKindEvent}, QueueCap: 16,
	})
	drainSynced(t, sub)
	for i := 0; i < 6; i++ {
		publishSized(t, f, 100)
		params := mustEvent(t, nextFrame(t, sub))
		if params.Seq != uint64(i+1) {
			t.Fatalf("实时第 %d 条 seq = %d，期望 %d", i+1, params.Seq, i+1)
		}
	}
	if last := f.LastSeq(pushTestSession); last != 6 {
		t.Fatalf("LastSeq = %d，期望 6", last)
	}
	if _, err := f.Ack(ctx, "obs-live-seq", map[string]uint64{pushTestSession: 5}); err != nil {
		t.Fatalf("Ack 失败：%v", err)
	}
	got, err := f.Get(ctx, "obs-live-seq")
	if err != nil {
		t.Fatalf("Get 失败：%v", err)
	}
	if got.Cursors[pushTestSession] != 5 {
		t.Fatalf("游标 = %d，期望 5", got.Cursors[pushTestSession])
	}

	// 环里只剩 seq 6（100 字节预算 120）。
	reconnect := registerObserver(t, f, contracthub.Observation{
		ObserverID: "obs-live-seq-2", DriverID: "gui", Kind: "gui",
		Kinds: []string{apphub.PushKindEvent}, QueueCap: 16,
		FromCursor: 4,
	})
	gap := mustGap(t, nextFrame(t, reconnect))
	if gap.FromSeq != 5 || gap.ToSeq != 5 || gap.Dropped != 1 || gap.Reason != apphub.GapReasonReplayTruncated {
		t.Fatalf("gap = %+v，期望丢 [5,5]", gap)
	}
	expectReplayFrame(t, reconnect, 6, 6, 1, true)
	if synced := nextFrame(t, reconnect); synced.Method != contracthub.MethodSynced {
		t.Fatalf("replay 之后 = %s，期望 synced", synced.Method)
	}
}

// 默认字节预算存在且为正，nil/未配置时仍受有界约束。
func TestDefaultReplayBytesCapIsBounded(t *testing.T) {
	if apphub.DefaultReplayBytesCap <= 0 {
		t.Fatalf("DefaultReplayBytesCap = %d，必须为正", apphub.DefaultReplayBytesCap)
	}
}
