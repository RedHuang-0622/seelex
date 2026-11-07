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
	"testing"
	"time"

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
//	replayLimit  把**重放窗口**压到很小（只压窗口，不压推队列——队列深度由调用方
//	             的 QueueCap 决定，与真板一致），用来触发"窗口已淘汰"分支；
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
	// journal 是"板侧环形缓冲"的入口：发布路径把它写满，补取就从它里面回答。
	journal <-chan application.Event
	mu      sync.Mutex
	acked   map[string]uint64
}

func newHubObservations(hub *event.EventHub) *hubObservations {
	fake := &hubObservations{hub: hub, acked: map[string]uint64{}}
	// journal 是"板的日志"的替身：一条常驻订阅把发布过的事件记下来，补取（FromCursor）
	// 就从它里面取。为什么不能靠新建订阅重放——EventHub 的新订阅只有自己的窗口，
	// 拿不到注册之前的事件；而板上补取正是要拿"注册之前"的那段。
	journal := hub.SubscribeWithReplay(func(application.Event) bool { return true }, 256, 4096)
	fake.journal = journal.Events
	go func() {
		for item := range journal.Events {
			fake.recordJournal(item)
		}
	}()
	return fake
}

// recordJournal 把一条事件记进"板的日志"，并按 replayLimit 截断。
func (fake *hubObservations) recordJournal(item application.Event) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.recordJournalLocked(item)
}

func (fake *hubObservations) recordJournalLocked(item application.Event) {
	fake.log = append(fake.log, item)
	if fake.replayLimit > 0 && len(fake.log) > fake.replayLimit {
		fake.log = append(fake.log[:0], fake.log[len(fake.log)-fake.replayLimit:]...)
	}
}

// drainJournal 把"已经发布、但记录 goroutine 还没抄完"的事件同步抄完。
//
// 真板的补取是对环形缓冲的**同步查询**：Publish 返回时那条事件就已经在缓冲里。
// 替身原先只靠后台 goroutine 抄日志，于是"窗口是否还覆盖 FromCursor"这个回答
// 取决于那条 goroutine 调度到哪儿——负载下它会落后，回答退化成"还覆盖"，Bridge
// 据此只重推不整份重拉，用例于是在毫无竞态的地方间歇红。这里在回答前先把 hub
// 已经投递到本订阅的事件抄完：答案只取决于"发布过什么"，与调度无关。
func (fake *hubObservations) drainJournal() {
	for {
		select {
		case item, ok := <-fake.journal:
			if !ok {
				return
			}
			fake.recordJournal(item)
		default:
			return
		}
	}
}

func (fake *hubObservations) Observe(_ context.Context, options port.ObservationOptions) (<-chan port.Push, error) {
	if fake.onRegister != nil {
		fake.onRegister(options)
	}
	if fake.subscribeErr != nil {
		return nil, fake.subscribeErr
	}
	capacity := options.QueueCap
	window := 0
	if capacity < 1 {
		capacity = 1
	}
	if fake.replayLimit > 0 {
		// 只压重放窗口——这是一条用例要的"窗口已被淘汰"的前提；队列深度仍按调用方
		// 要的 QueueCap 给（真板的 observer.register 队列也是这个值）。原先连队列
		// 一起压到 1，等于给替身装了一条真板没有的"随手丢"投递腿：一次紧密发布就能
		// 把载荷连缺口标记一起丢干净（回归用例见
		// TestObservationsKeepABurstWhenTheReplayWindowIsSmall，旧写法下它只剩 1/6）。
		window = fake.replayLimit
	}
	sessionID := ""
	for _, candidate := range options.SessionIDs {
		if candidate != boardStreamID {
			sessionID = candidate
			break
		}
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
	// currentSubscription() 要的是"流式订阅"（Bridge.Start 注册的那个）。一次性
	// 补取注册（FromCursor>0）也会走到这里，但它拿不到后续事件，覆盖进去只会让
	// 等水位的用例盯上一个永远停在水位 0 的订阅。
	if options.FromCursor == 0 {
		fake.subscription = subscription
	}
	fake.mu.Unlock()

	if options.FromCursor > 0 {
		fake.drainJournal()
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
		// pendingGap：队列满时先记住"这里丢了一条"，等下一次塞得进去就把缺口
		// **显式**投出去。缺口标记本身绝不许丢——丢了，运输腿丢载荷这件事就没有
		// 任何信号到达 Bridge，Bridge 只会在"我这儿没有缺口"上永远沉默。
		pendingGap := false
		for item := range subscription.Events {
			frame := pushOfEvent(item)
			if pendingGap {
				frame = port.Push{Method: port.PushLocalGap}
			}
			select {
			case frames <- frame:
				pendingGap = false
			default:
				pendingGap = true
			}
		}
		if pendingGap {
			select {
			case frames <- port.Push{Method: port.PushLocalGap}:
			default:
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

// TestObservationsKeepABurstWhenTheReplayWindowIsSmall 是"替身的投递腿不许丢载荷"
// 的回归用例：replayLimit 只该压**重放窗口**（那才是"窗口已淘汰"的前提），不许把
// 推队列一起压到 1——真板 `observer.register` 的队列深度就是调用方给的 QueueCap。
// 原先连队列压到 1 的写法，让一次紧密发布（6 条）里只剩 1 条到达上层；而 Bridge
// 从"投递"本身看不出丢了东西（EventEmitter 无返回值），于是窗口淘汰用例在负载下
// 间歇停在"resync 一次都不来"，看着像期限不够，其实是信号从没产生。
//
// 全程不睡：读够 6 帧就是同步点。
func TestObservationsKeepABurstWhenTheReplayWindowIsSmall(t *testing.T) {
	hub := event.NewEventHub()
	fake := newHubObservations(hub)
	fake.mu.Lock()
	fake.replayLimit = 2 // 只要窗口小：发布 6 条后只剩最后两条可补取
	fake.mu.Unlock()

	frames, err := fake.Observe(context.Background(), port.ObservationOptions{Kind: "gui", QueueCap: 8})
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	for index := 1; index <= 6; index++ {
		hub.Publish(application.EventSnapshotChanged, uint64(index), "", nil)
	}
	seen := make([]uint64, 0, 6)
	for len(seen) < 6 {
		select {
		case push, ok := <-frames:
			if !ok {
				t.Fatalf("frames closed after %d frames: %v", len(seen), seen)
			}
			if push.Method != port.PushEvent {
				t.Fatalf("frame %d is %q, want event (投递腿把载荷丢了)", len(seen)+1, push.Method)
			}
			seen = append(seen, push.Seq)
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d of 6 frames arrived: %v", len(seen), seen)
		}
	}
	for index, seq := range seen {
		if seq != uint64(index+1) {
			t.Fatalf("frame %d has seq %d, want %d", index+1, seq, index+1)
		}
	}

	// 窗口只剩 5、6：从 1 补取必须回答"补不齐"，且这个回答只取决于"发布过什么"，
	// 不许取决于抄日志那条 goroutine 调度到哪儿（fake.drainJournal 的由来）。
	replayFrames, err := fake.Observe(context.Background(), port.ObservationOptions{
		Kind: "gui.replay", QueueCap: 8, FromCursor: 1,
	})
	if err != nil {
		t.Fatalf("Observe(replay): %v", err)
	}
	select {
	case first, ok := <-replayFrames:
		if !ok {
			t.Fatal("replay answered nothing")
		}
		if first.Method != port.PushGap {
			t.Fatalf("replay from cursor 1 answered %q, want gap (窗口只剩 5、6)", first.Method)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("replay did not answer")
	}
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
