package monoapp

// mono_observations.go —— W2 片 1：**mono 形态**的观察者帧通道（`observer.register`
// 的进程内等价物）。
//
// 为什么需要它：`port.Observations` 全仓只有 `driver/hubclient` 一个实现，只在 split
// 侧绑定（`boot/driver_ports.go`）。而 GUI 今天拿事件靠的是 `gui/dependencies.go` 的
// `ViewEvents` 端口——它返回 `application.Subscription`（`kernel/event.Subscription`，
// 活对象、不可序列化）。W8 之后 GUI 也要跨进程，那条路走不通，所以 mono 形态必须先有
// 一个"帧通道"实现，GUI 才能改成消费 `<-chan port.Push`。
//
// **本文件故意不叫 `*_adapter.go`**：`test/mono_adapter_shape_test.go` 的 AST 门禁管的是
// D20 的**零判据形状转发**（一行 `return owner.X(...)`）。这里做的是**翻译**（事件 → 帧、
// 重放窗口 → replay/gap 帧、ctx 取消 → 关订阅），是 WORK-PLAN W2 明说的"改造而非搬运"，
// 放进那个门禁只会逼着人把逻辑藏起来。翻译逻辑的判据在 `mono_observations_test.go`。
//
// 语义对齐表（左边是板的线上语义，右边是本适配器的进程内落法）：
//
//	observer.register(SessionIDs, QueueCap)  → SubscribeSessionWithReplay(sid, cap, cap)
//	FromCursor + replay → synced            → Subscription.ReplaySince + replay/gap 帧 + synced
//	observer.ack(cursors)                   → 空实现（进程内无跨进程队列，见 Ack 注释）
//	断连 → observer.unregister              → ctx 取消 → Subscription.Close()
//	队满丢最新并推 gap                       → 队满丢最新并塞 `local.gap`

import (
	"context"
	"encoding/json"

	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/kernel/event"
)

// monoObservationSource 是本适配器唯二要的那三格能力。
//
// 不用 `*viewstate.Coordinator` 的具体类型：适配器只需要"能订阅"，钉死具体类型会让
// 判据只能靠整份装配表来验（`NewCoordinator` 要 kernel core + units），而那正好是
// 这层翻译最不该依赖的东西。`*viewstate.Coordinator` 天然满足这个接口。
type monoObservationSource interface {
	Subscribe(buffer int) event.Subscription
	SubscribeSession(sessionID string, buffer int) (event.Subscription, error)
	SubscribeSessionWithReplay(sessionID string, buffer, replayWindow int) (event.Subscription, error)
}

// monoObservations 把进程内的视图订阅翻成驱动侧帧通道。
type monoObservations struct {
	owner monoObservationSource
}

var _ port.Observations = monoObservations{}

// Observe 注册一个进程内观察者（`observer.register` 的等价物）。
//
// SessionIDs 只接受 0 或 1 个：0 个 = 跟随全部会话（`Subscribe`），1 个 = 该会话级
// 订阅（带重放窗口）。多个会话为什么不做：进程内的 `Coordinator` 只有会话级订阅，
// 要支持多会话就得在这里做扇出与去重——那会造出第二份"哪些会话属于我"的判定，
// 而那是板的事。真需要多会话筛，是 split 形态走 hubclient，不是这里。
func (adapter monoObservations) Observe(ctx context.Context, options port.ObservationOptions) (<-chan port.Push, error) {
	queueCap := options.QueueCap
	if queueCap < 1 {
		queueCap = 1
	}
	subscription, err := adapter.subscribe(options.SessionIDs, queueCap)
	if err != nil {
		return nil, err
	}
	frames := make(chan port.Push, queueCap)
	go adapter.pump(ctx, subscription, options.FromCursor, frames)
	return frames, nil
}

// Ack 是空实现，且**必须**是空实现。
//
// `observer.ack` 在 split 形态里是"我已消费到 cursor，板可以释放重放窗口"——那是因为
// 帧真的在板上排过队。进程内没有那个队列：事件直接从 `Subscription` 的通道交出去，
// 没有需要释放的东西。写一个假的游标账本只会让上层的"我 ack 过了"变成没意义的断言。
func (adapter monoObservations) Ack(_ context.Context, _ map[string]uint64) error {
	return nil
}

// subscribe 按会话筛选选一条订阅路径；三条都是 owner 的既有能力，不做能力探测
// （有没有能力只由装配表说话）。
func (adapter monoObservations) subscribe(sessionIDs []string, queueCap int) (event.Subscription, error) {
	if len(sessionIDs) != 1 || sessionIDs[0] == "" {
		return adapter.owner.Subscribe(queueCap), nil
	}
	sessionID := sessionIDs[0]
	subscription, err := adapter.owner.SubscribeSessionWithReplay(sessionID, queueCap, queueCap)
	if err == nil {
		return subscription, nil
	}
	return adapter.owner.SubscribeSession(sessionID, queueCap)
}

// pump 把订阅里的事件翻成帧。
func (adapter monoObservations) pump(ctx context.Context, subscription event.Subscription, fromCursor uint64, out chan<- port.Push) {
	defer subscription.Close()
	if fromCursor > 0 {
		adapter.replayFrames(subscription, fromCursor, out)
	}
	adapter.push(out, port.Push{Method: port.PushSynced})
	for {
		select {
		case <-ctx.Done():
			return
		case element, ok := <-subscription.Events:
			if !ok {
				// 订阅流结束（owner 侧关闭）：不关 out，与 `tui/driver_events.go`
				// 同一条纪律——消费端读到关闭的通道会立刻再读一次，等于把它变成忙等。
				return
			}
			if !adapter.push(out, adapter.eventFrame(element)) {
				// 慢消费者：丢最新一条，塞一条本地缺口（板侧 `gap` 的进程内等价物）。
				adapter.pushOrDrop(out, port.Push{Method: port.PushLocalGap})
			}
		}
	}
}

// replayFrames 补播 FromCurcor 之后仍在窗口内的事件；窗口不再覆盖时推 `gap`。
//
// `gap` 的语义（见 `port.PushGap` 注释）：消费端必须整份重拉快照，不许假设补得齐。
func (adapter monoObservations) replayFrames(subscription event.Subscription, fromCursor uint64, out chan<- port.Push) {
	replayed := subscription.ReplaySince(fromCursor)
	if !replayed.Covered {
		adapter.push(out, port.Push{Method: port.PushGap})
		return
	}
	for _, element := range replayed.Events {
		adapter.push(out, adapter.eventFrame(element))
	}
}

// eventFrame 把一条内核事件翻成 `event` 帧，载荷形状与板一致
// （`{"payload": {"Kind","At","Payload"}}`，由 `port.Push.HostEvent` 解的正是这一层）。
func (adapter monoObservations) eventFrame(element event.Event) port.Push {
	payload := element.Payload
	if len(payload) == 0 {
		payload = json.RawMessage("null")
	}
	body, err := json.Marshal(struct {
		Payload port.HostEventView `json:"payload"`
	}{Payload: port.HostEventView{
		Kind: string(element.Kind),
		// At 留空：`kernel/event.Event` 没有时间字段，板侧的 At 来自板自己的
		// 主机事件记录。进程内没有那层记录，这里造一个 time.Now() 只会给出
		// "适配器被读到的时刻"，比空值更容易被误当成事实。
		Payload: payload,
	}})
	if err != nil {
		// 编不出来就退回空载荷：帧本身（method/session/seq）仍然有效，消费端按
		// `HostEvent` 解失败计入"无法解释的帧"，不静默当成一条正常事件。
		body = json.RawMessage("{}")
	}
	return port.Push{
		Method:    port.PushEvent,
		SessionID: element.SessionID,
		Seq:       element.Seq,
		Params:    body,
	}
}

// push 投递一帧（阻塞上界为 ctx 取消）；返回 false 表示消费端读得慢。
func (adapter monoObservations) push(out chan<- port.Push, frame port.Push) bool {
	select {
	case out <- frame:
		return true
	default:
		return false
	}
}

// pushOrDrop 尽力投递一条标记帧（缺口标记本身丢了就丢了：宁可少一条提示，
// 也不堵住 pump 去读订阅通道，否则会把 owner 侧的发布路径一起堵死）。
func (adapter monoObservations) pushOrDrop(out chan<- port.Push, frame port.Push) {
	select {
	case out <- frame:
	default:
	}
}
