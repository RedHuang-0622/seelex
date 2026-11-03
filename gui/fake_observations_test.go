package gui

// fake_observations_test.go —— 两个测试替身，顶掉片 3 删掉的 `ViewEvents` 端口。
//
// 为什么要有它们：W2 片 3 之后 GUI 只有一条事件通道——`port.Observations`（板的
// `observer.register` 那一格）。测试要么给一条真的帧通道，要么就没法测 Bridge 的
// 投递/回执/重推（C4）。替身有两份，因为两类用例要的东西不同：
//
//	hubObservations      架在 `event.EventHub` 上：C4 的窗口/重放/淘汰语义要真 hub 才有；
//	coordinatorObservations 架在真的 `viewstate.Coordinator` 上：装配表用例要"真对象"。

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/RedHuang-0622/seelex/application"
	viewstate "github.com/RedHuang-0622/seelex/application/session/viewstate"
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/kernel/event"
)

// ── 架在 EventHub 上的帧通道 ────────────────────────────────────────────────

// hubObservations 把"板上的一格观察者"实现在进程内的 EventHub 上。
//
// 三个旋钮是 C4 用例要的，且必须与旧端口的语义一致：
//
//	replayLimit  强制把重放窗口压到很小，用来触发"窗口已淘汰"分支；
//	replayRequests 记录带窗口的注册次数（用例断言 Bridge 必须申请窗口）；
//	droppedSeq   不使用（丢事件发生在渲染层，由 appliedRenderer 模拟）。
type hubObservations struct {
	hub            *event.EventHub
	replayLimit    int
	replayRequests int
	subscription   application.Subscription
	// subscribeErr 让"注册失败"可测（片 3 之后失败的表现是死流 + 日志，不是静默回退）。
	subscribeErr error
	// log 是日志替身（见 newHubObservations）。
	log []application.Event
	// onRegister 用来记录注册参数（会话切换用例断言 Brideg 用哪个 session 注册）。
	onRegister func(options port.ObservationOptions)
	mu         sync.Mutex
	acked      map[string]uint64
}

func newHubObservations(hub *event.EventHub) *hubObservations {
	fake := &hubObservations{hub: hub, acked: map[string]uint64{}}
	// journal 是"板的日志"的替身：一条常驻订阅把发布过的事件记下来，补取（FromCursor）
	// 就从它里面取。为什么不能靠新建订阅重放——EventHub 的新订阅只有自己的窗口，
	// 拿不到注册之前的事件；而板上补取正是要拿"注册之前"的那段。
	journal := hub.SubscribeWithReplay(func(application.Event) bool { return true }, 256, 4096)
	go func() {
		for item := range journal.Events {
			fake.mu.Lock()
			fake.log = append(fake.log, item)
			if fake.replayLimit > 0 && len(fake.log) > fake.replayLimit {
				fake.log = fake.log[len(fake.log)-fake.replayLimit:]
			}
			fake.mu.Unlock()
		}
	}()
	return fake
}

func (fake *hubObservations) Observe(_ context.Context, options port.ObservationOptions) (<-chan port.Push, error) {
	if fake.onRegister != nil {
		fake.onRegister(options)
	}
	if fake.subscribeErr != nil {
		return nil, fake.subscribeErr
	}
	capacity, window := options.QueueCap, options.QueueCap
	if capacity < 1 {
		capacity = 1
	}
	if fake.replayLimit > 0 {
		capacity, window = 1, fake.replayLimit
	}
	sessionID := ""
	if len(options.SessionIDs) == 1 {
		sessionID = options.SessionIDs[0]
	}
	fake.mu.Lock()
	fake.replayRequests++
	var subscription application.Subscription
	if sessionID == "" {
		subscription = fake.hub.Subscribe(capacity)
	} else {
		target := sessionID
		subscription = fake.hub.SubscribeWithReplay(func(item application.Event) bool {
			return item.SessionID == "" || item.SessionID == target
		}, capacity, window)
	}
	fake.subscription = subscription
	fake.mu.Unlock()

	if options.FromCursor > 0 {
		fake.mu.Lock()
		replay := make([]application.Event, 0, len(fake.log))
		covered := true
		for _, item := range fake.log {
			if item.Seq > options.FromCursor {
				replay = append(replay, item)
			}
		}
		// 窗口已淘汰：最老的留存序号比 FromCursor+1 还大，说明中间那段补不回来了。
		if len(fake.log) > 0 && fake.log[0].Seq > options.FromCursor+1 {
			covered = false
		}
		fake.mu.Unlock()
		frames := make(chan port.Push, len(replay)+2)
		if !covered {
			frames <- port.Push{Method: port.PushGap}
		}
		for _, item := range replay {
			frames <- pushOfEvent(item)
		}
		frames <- port.Push{Method: port.PushSynced}
		close(frames)
		return frames, nil
	}

	frames := make(chan port.Push, capacity)
	go func() {
		for item := range subscription.Events {
			select {
			case frames <- pushOfEvent(item):
			default:
				// 慢消费者：丢最新一条并塞缺口标记（与板侧同口径）。
				select {
				case frames <- port.Push{Method: port.PushLocalGap}:
				default:
				}
			}
		}
	}()
	return frames, nil
}

func (fake *hubObservations) Ack(_ context.Context, cursors map[string]uint64) error {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	for key, value := range cursors {
		fake.acked[key] = value
	}
	return nil
}

func (fake *hubObservations) ackedSeq(sessionID string) uint64 {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return fake.acked[sessionID]
}

// pushOfEvent 把内核事件编成 `event` 帧（载荷形状与板一致）。
func pushOfEvent(item application.Event) port.Push {
	payload := item.Payload
	if len(payload) == 0 {
		payload = json.RawMessage("null")
	}
	body, _ := json.Marshal(struct {
		Payload port.HostEventView `json:"payload"`
	}{Payload: port.HostEventView{Kind: string(item.Kind), Payload: payload}})
	return port.Push{
		Method:    port.PushEvent,
		SessionID: item.SessionID,
		Seq:       item.Seq,
		Params:    body,
	}
}

// ── 架在真 Coordinator 上的帧通道（装配表用例用）─────────────────────────────

type coordinatorObservations struct {
	owner *viewstate.Coordinator
	mu    sync.Mutex
	acked map[string]uint64
}

func newCoordinatorObservations(owner *viewstate.Coordinator) *coordinatorObservations {
	return &coordinatorObservations{owner: owner, acked: map[string]uint64{}}
}

func (fake *coordinatorObservations) Observe(_ context.Context, options port.ObservationOptions) (<-chan port.Push, error) {
	capacity := options.QueueCap
	if capacity < 1 {
		capacity = 1
	}
	sessionID := ""
	if len(options.SessionIDs) == 1 {
		sessionID = options.SessionIDs[0]
	}
	var subscription application.Subscription
	if sessionID == "" {
		subscription = fake.owner.Subscribe(capacity)
	} else {
		windowed, err := fake.owner.SubscribeSessionWithReplay(sessionID, capacity, capacity)
		if err != nil {
			return nil, err
		}
		subscription = windowed
	}
	frames := make(chan port.Push, capacity)
	go func() {
		for item := range subscription.Events {
			select {
			case frames <- pushOfEvent(item):
			default:
			}
		}
	}()
	return frames, nil
}

func (fake *coordinatorObservations) Ack(_ context.Context, cursors map[string]uint64) error {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	for key, value := range cursors {
		fake.acked[key] = value
	}
	return nil
}
