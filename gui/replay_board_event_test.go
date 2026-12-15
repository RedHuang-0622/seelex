package gui

// replay_board_event_test.go —— 复现 case6：重放帧里的 board_event 被错投影成
// 会话事件（kind=board_event, session=@board），触发 Bridge 漂移重订阅死循环：
//
//	重注册(带 from_cursor) → 板回 replay(board_event,@board) → pump 错误投影成
//	普通事件 → relay 判 session 漂移 → resubscribe → 再重放……（88 次 ready）
//
// 判据是两条：
//  1. `replay` 帧里的 `event` / `board_event` 条目必须按原始 push 种类走同一份
//     投影（与实时帧一致），不得把 push 种类当宿主事件 kind；
//  2. 重放出的 board_event 不得推进会话游标，也不得触发 Bridge 重订阅。

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// rawReplayPush 按板侧真实 EventParams 形状造 replay 帧（Kind 是 push 种类）。
func rawReplayPush(t *testing.T, entries []map[string]any) port.Push {
	t.Helper()
	params, err := json.Marshal(map[string]any{
		"session_id": entries[0]["session_id"],
		"from_seq":   entries[0]["seq"],
		"to_seq":     entries[len(entries)-1]["seq"],
		"count":      len(entries),
		"events":     entries,
	})
	if err != nil {
		t.Fatalf("构造 replay 帧失败: %v", err)
	}
	return port.Push{Method: port.PushReplay, Params: params}
}

func TestFrameViewStreamReplayKeepsPushProjection(t *testing.T) {
	fake := newFakeObservations()
	stream, err := openFrameViewStream(context.Background(), fake, "s-1", 8, 0)
	if err != nil {
		t.Fatalf("openFrameViewStream: %v", err)
	}
	defer stream.Close()

	// 正常会话事件：push 种类是 "event"，payload 是 HostEvent 信封。
	hostEvent, err := json.Marshal(map[string]any{
		"kind":    string(application.EventMessageAdded),
		"payload": map[string]any{"n": 7},
	})
	if err != nil {
		t.Fatalf("构造 host event: %v", err)
	}
	fake.pushes <- rawReplayPush(t, []map[string]any{{
		"session_id": "s-1",
		"seq":        7,
		"kind":       port.PushEvent,
		"payload":    json.RawMessage(hostEvent),
	}})
	item := readEvent(t, stream.Events())
	if item.Kind != application.EventMessageAdded || item.SessionID != "s-1" || item.Seq != 7 {
		t.Fatalf("event 重放投影错误: %+v", item)
	}
	if string(item.Payload) != `{"n":7}` {
		t.Fatalf("event 重放载荷错误: %s", item.Payload)
	}

	// 板级事件：push 种类是 "board_event"，不能被当成宿主事件 kind。
	boardPayload, _ := json.Marshal(map[string]any{"kind": "sessions.changed"})
	fake.pushes <- rawReplayPush(t, []map[string]any{{
		"session_id": boardStreamID,
		"seq":        8,
		"kind":       port.PushBoardEvent,
		"payload":    json.RawMessage(boardPayload),
	}})
	board := readEvent(t, stream.Events())
	if board.Kind != application.EventBoardEvent {
		t.Fatalf("board_event 重放被错投影成 %q（必须仍是 board.event）", board.Kind)
	}
	if board.SessionID == boardStreamID {
		t.Fatalf("board_event 重放把保留流 @board 当成会话键: %+v", board)
	}
	if got := stream.Watermark(); got != 7 {
		t.Fatalf("板级重放污染会话水位: Watermark=%d, want 7", got)
	}
	if sessionID, _ := stream.Cursor(); sessionID == boardStreamID {
		t.Fatalf("板级重放污染会话游标: %q", sessionID)
	}
}

func TestFrameViewStreamReplaySinceSkipsRegistrationAfterClose(t *testing.T) {
	fake := newFakeObservations()
	stream, err := openFrameViewStream(context.Background(), fake, "s-1", 8, 0)
	if err != nil {
		t.Fatalf("openFrameViewStream: %v", err)
	}
	stream.Close()
	before := len(fake.observed)
	result := stream.ReplaySince(3)
	if !result.Covered {
		t.Fatalf("关闭后的流没有可补取窗口，必须 Covered=true：%+v", result)
	}
	if after := len(fake.observed); after != before {
		t.Fatalf("关闭后的 ReplaySince 仍尝试注册观察者（%d → %d）", before, after)
	}
}

// replayingBoardObservations 是单观察者语义的观察者桩：
//   - 主订阅（Kind=gui）带 from_cursor>0 时返回一条 @board 的 board_event replay；
//   - 补取注册（Kind=gui.replay）与真 hubclient 一样被本地拒绝。
type replayingBoardObservations struct {
	mu            sync.Mutex
	mainRegisters int
	live          chan port.Push
}

func (fake *replayingBoardObservations) Observe(_ context.Context, options port.ObservationOptions) (<-chan port.Push, error) {
	if options.Kind == "gui.replay" {
		return nil, errors.New("hubclient: 本连接已注册过观察者")
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.mainRegisters++
	if options.FromCursor == 0 {
		fake.live = make(chan port.Push, 8)
		return fake.live, nil
	}
	channel := make(chan port.Push, 4)
	payload, _ := json.Marshal(map[string]any{"kind": "sessions.changed"})
	params, _ := json.Marshal(map[string]any{
		"session_id": boardStreamID,
		"from_seq":   8,
		"to_seq":     8,
		"count":      1,
		"events": []map[string]any{{
			"session_id": boardStreamID,
			"seq":        8,
			"kind":       port.PushBoardEvent,
			"payload":    json.RawMessage(payload),
		}},
	})
	channel <- port.Push{Method: port.PushReplay, SessionID: boardStreamID, Seq: 0, Params: params}
	channel <- port.Push{Method: port.PushSynced}
	return channel, nil
}

func (fake *replayingBoardObservations) Ack(context.Context, map[string]uint64) error { return nil }
func (fake *replayingBoardObservations) Unobserve(context.Context) error              { return nil }

func (fake *replayingBoardObservations) registers() int {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return fake.mainRegisters
}

func TestBridgeDoesNotResubscribeLoopOnReplayedBoardEvent(t *testing.T) {
	app := &sessionAwareFakeApplication{fakeApplication: newFakeApplication()}
	app.snapshotMu.Lock()
	app.snapshot.Session = application.SessionState{ID: "s-1"}
	app.snapshotMu.Unlock()
	deps := app.deps()
	observations := &replayingBoardObservations{}
	deps.Observations = observations

	bridge, err := NewBridge(deps, Options{})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	var readyCount, boardCount, otherCount atomic.Int64
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		bridge.Stop()
	})
	bridge.Start(ctx, func(_ context.Context, name string, payload any) {
		if name == "seelex:ready" {
			readyCount.Add(1)
			return
		}
		if name != eventName {
			return
		}
		event, ok := payload.(application.Event)
		if !ok {
			return
		}
		if event.Kind == application.EventBoardEvent {
			boardCount.Add(1)
			return
		}
		otherCount.Add(1)
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && readyCount.Load() < 1 {
		time.Sleep(2 * time.Millisecond)
	}
	if readyCount.Load() != 1 {
		t.Fatalf("首订阅没有发出 ready: %d", readyCount.Load())
	}

	// 渲染层确认到 5：后续重注册带 from_cursor=5，板会补播 @board seq8。
	bridge.AckEvents(5)
	bridge.resubscribeWithSnapshot(bridge.viewSnapshot())

	waitUntil := time.Now().Add(2 * time.Second)
	for time.Now().Before(waitUntil) && boardCount.Load() < 1 {
		time.Sleep(2 * time.Millisecond)
	}
	// 给重订阅循环留出足够回合：旧实现 200ms 内会刷出几十次 ready。
	time.Sleep(200 * time.Millisecond)

	if got := observations.registers(); got != 2 {
		t.Fatalf("重放 @board board_event 触发了重订阅循环: registers=%d want 2", got)
	}
	if got := readyCount.Load(); got != 2 {
		t.Fatalf("重放 @board board_event 触发了 ready 风暴: ready=%d want 2", got)
	}
	if got := boardCount.Load(); got < 1 {
		t.Fatalf("重放出的 board.event 没有交付渲染层: %d", got)
	}
	if got := otherCount.Load(); got != 0 {
		t.Fatalf("重放出的板级事件被当成普通会话事件交付: %d", got)
	}
}
