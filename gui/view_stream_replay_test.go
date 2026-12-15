package gui

// view_stream_replay_test.go —— 板侧 `replay` 帧必须展开成事件（W1 A 的观察者重放）。
//
// 重拨成功后，驱动按每会话游标重放 observer.register，板子先回一条 `replay`
// （载荷是 events 数组）再回 `synced`。旧实现只认 `event` 帧，`replay` 被静默
// 丢掉——"重放观察者"于是只恢复了连接、没恢复事件流。本文件钉住两条消费路径：
//
//	1. 实时 pump：replay 里的每条事件都要交给渲染层；
//	2. 同步补取 ReplaySince：replay 段计入返回的 Events（Covered=true）。

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// replayPush 造一条板侧 `replay` 帧（形状对齐 application/hub.ReplayParams）。
func replayPush(t *testing.T, sessionID string, seqs ...uint64) port.Push {
	t.Helper()
	events := make([]map[string]any, 0, len(seqs))
	for _, seq := range seqs {
		// 板侧 EventParams 的 kind 是 push 种类（"event"），payload 才是宿主事件
		// 信封（HostEvent）；与 Fanout.buildBacklogLocked 的输出逐字一致。
		hostEvent, err := json.Marshal(map[string]any{
			"kind":    string(application.EventMessageAdded),
			"payload": map[string]any{"n": seq},
		})
		if err != nil {
			t.Fatalf("构造 HostEvent 失败: %v", err)
		}
		events = append(events, map[string]any{
			"session_id": sessionID,
			"seq":        seq,
			"kind":       port.PushEvent,
			"payload":    json.RawMessage(hostEvent),
		})
	}
	params, err := json.Marshal(map[string]any{
		"session_id": sessionID, "from_seq": seqs[0], "to_seq": seqs[len(seqs)-1],
		"count": len(seqs), "events": events,
	})
	if err != nil {
		t.Fatalf("构造 replay 帧失败: %v", err)
	}
	return port.Push{Method: port.PushReplay, SessionID: sessionID, Params: params}
}

// TestFrameViewStreamExpandsReplayFrames 是实时路径的红/绿判据。
func TestFrameViewStreamExpandsReplayFrames(t *testing.T) {
	fake := newFakeObservations()
	stream, err := openFrameViewStream(context.Background(), fake, "s-1", 8, 0)
	if err != nil {
		t.Fatalf("openFrameViewStream: %v", err)
	}
	defer stream.Close()

	fake.pushes <- replayPush(t, "s-1", 8, 9)
	for _, want := range []uint64{8, 9} {
		item := readEvent(t, stream.Events())
		if item.Kind != application.EventMessageAdded || item.SessionID != "s-1" || item.DeliverySeq != want {
			t.Fatalf("replay 第 %d 条没展开对: %+v", want, item)
		}
	}
	if stream.Watermark() != 9 {
		t.Fatalf("replay 之后水位 = %d want 9", stream.Watermark())
	}
}

// TestFrameViewStreamReplaySinceIncludesReplaySegment 是同步补取路径的判据。
func TestFrameViewStreamReplaySinceIncludesReplaySegment(t *testing.T) {
	fake := newFakeObservations()
	fake.replay = []port.Push{replayPush(t, "s-1", 8, 9), {Method: port.PushSynced}}
	stream, err := openFrameViewStream(context.Background(), fake, "s-1", 8, 0)
	if err != nil {
		t.Fatalf("openFrameViewStream: %v", err)
	}
	defer stream.Close()

	result := stream.ReplaySince(7)
	if !result.Covered || len(result.Events) != 2 {
		t.Fatalf("ReplaySince 必须把 replay 段计入结果（covered=true, 2 条），实得 %+v", result)
	}
	if result.Events[0].DeliverySeq != 8 || result.Events[1].DeliverySeq != 9 {
		t.Fatalf("补取事件序号不对: %+v", result.Events)
	}
}
