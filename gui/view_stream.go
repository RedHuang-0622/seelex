package gui

// view_stream.go —— GUI 事件管道与**传输无关**的那一层（W2 片 2）。
//
// 背景：Bridge 的事件管道原本直接吃 `application.Subscription`——那是
// `kernel/event.Subscription`，**进程内活对象**：`<-chan Event` + 未导出的
// `replay/watermark/close` 闭包。W8 之后 GUI 也要跨进程，这个对象过不了线。
//
// 于是把管道需要的四格能力抽成 `viewStream`，给两份实现：
//   - `legacyViewStream`：包 `application.Subscription`（今天 mono 的既有路径）；
//   - `frameViewStream`：吃 `<-chan port.Push`（板的帧通道，`observer.register` 那一格）。
//
// 为什么不是"直接删旧路径"：`Bridge` 的投递/回执/重推协议（C4）是渲染层契约的一部分，
// 一次改掉传输与协议两件事，出错时无法区分是哪一层坏的。片 3 才删 legacy。
//
// **`ReplayEvents` 的同步语义没有变**：渲染层的 `invoke("ReplayEvents", sinceSeq)` 今天
// 拿的是同步返回值。帧通道上做不到"同步重放"——所以 `frameViewStream.ReplaySince`
// 用 `FromCursor` **重注册一次**并排干 `replay … synced` 段，把结果同步交回。代价是
// 一次注册往返，但这条路径本来就是 C4 的补偿通道（跳号才走），不在热路径上。

import (
	"context"
	"time"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// replayRegistrationBudget 是"同步补取"那次一次性注册的时间上界。
const replayRegistrationBudget = 3 * time.Second

// viewStream 是 Bridge 事件管道需要的最小能力集。
//
// 四个方法逐个对着管道的真实用法：
//   - `Events`：relay 的取事件循环；
//   - `Watermark`：`catchUpRenderer` 判断"回执是否已追上投递"；
//   - `ReplaySince`：`ReplayEvents` 与 `catchUpRenderer` 的增量补取；
//   - `Ack`：把渲染层回执回给传输层（进程内是空操作，板上是 `observer.ack`）。
type viewStream interface {
	Events() <-chan application.Event
	Watermark() uint64
	ReplaySince(sinceSeq uint64) application.ReplayResult
	Ack(seq uint64)
	Close()
}

// legacyViewStream 包进程内订阅（mono 的既有路径）。
type legacyViewStream struct {
	subscription application.Subscription
}

// newLegacyViewStream 把活对象包成 viewStream。
func newLegacyViewStream(subscription application.Subscription) viewStream {
	return legacyViewStream{subscription: subscription}
}

func (stream legacyViewStream) Events() <-chan application.Event { return stream.subscription.Events }
func (stream legacyViewStream) Watermark() uint64                { return stream.subscription.DeliveryWatermark() }
func (stream legacyViewStream) ReplaySince(sinceSeq uint64) application.ReplayResult {
	return stream.subscription.ReplaySince(sinceSeq)
}

// Ack 是空操作：进程内的订阅没有跨进程队列，没有需要释放的游标。
func (stream legacyViewStream) Ack(uint64) {}

func (stream legacyViewStream) Close() { stream.subscription.Close() }

// frameViewStream 吃板侧帧通道（`observer.register` 那一格）。
type frameViewStream struct {
	observations port.Observations
	sessionID    string
	queueCap     int
	pushes       <-chan port.Push
	events       chan application.Event
	// closeOnce 保证底层 pump 只被取消一次（relay 换代与 Bridge.Stop 可能都调 Close）。
	cancel context.CancelFunc
	// lastSessionID 是最近一条交给上层的事件所属会话：`observer.ack` 的游标是
	// **按会话**记的，所以 ack 用它而不是注册时的筛选值（草稿期筛选值是空串）。
	lastSessionID string
	// lastSeq 是本流已交给上层的最大 seq（帧通道上没有"订阅内 delivery_seq"，
	// 用板的 seq 当游标：它单调递增，渲染层按它去重同样成立）。
	lastSeq uint64
}

// openFrameViewStream 注册一个观察者并按会话筛选，返回帧流。
//
// queueCap 同时用作板侧队列容量与本地转发缓冲：两个容量都设成"渲染层一次能追上的
// 量"，队满由板推 `gap`（或本地塞 `local.gap`），上层据此整份重拉快照。
func openFrameViewStream(ctx context.Context, observations port.Observations, sessionID string, queueCap int) (viewStream, error) {
	if queueCap < 1 {
		queueCap = 1
	}
	options := port.ObservationOptions{Kind: "gui", QueueCap: queueCap}
	if sessionID != "" {
		options.SessionIDs = []string{sessionID}
	}
	pushes, err := observations.Observe(ctx, options)
	if err != nil {
		return nil, err
	}
	streamContext, cancel := context.WithCancel(ctx)
	stream := &frameViewStream{
		observations: observations,
		sessionID:    sessionID,
		queueCap:     queueCap,
		pushes:       pushes,
		events:       make(chan application.Event, queueCap),
		cancel:       cancel,
	}
	go stream.pump(streamContext)
	return stream, nil
}

func (stream *frameViewStream) Events() <-chan application.Event { return stream.events }

func (stream *frameViewStream) Watermark() uint64 { return stream.lastSeq }

// Ack 把渲染层回执回给板（`observer.ack`）：板据此释放重放窗口。
func (stream *frameViewStream) Ack(seq uint64) {
	sessionID := stream.lastSessionID
	if sessionID == "" {
		sessionID = stream.sessionID
	}
	if sessionID == "" {
		// 连归属都没有（草稿期空会话 + 事件也没带 session）：没有可记的游标。
		// 不编一个空键回给板——那会让板的游标表里多一条无主记录。
		return
	}
	_ = stream.observations.Ack(context.Background(), map[string]uint64{sessionID: seq})
}

func (stream *frameViewStream) Close() { stream.cancel() }

// ReplaySince 同步补取：重注册一次（带 FromCursor），排干 `replay … synced` 段。
//
// 补不齐（收到 `gap`）时 `Covered=false`——上层必须整份重拉快照，这一点与
// `legacyViewStream` 的口径完全一致。
func (stream *frameViewStream) ReplaySince(sinceSeq uint64) application.ReplayResult {
	options := port.ObservationOptions{Kind: "gui.replay", QueueCap: stream.queueCap, FromCursor: sinceSeq}
	if stream.sessionID != "" {
		options.SessionIDs = []string{stream.sessionID}
	}
	// 补取是一次性注册：3 秒上界，超时就判"补不齐"（宁可让渲染层整份重拉，
	// 也不让这条补偿路径把 Wails 调用挂住）。
	ctx, cancel := context.WithTimeout(context.Background(), replayRegistrationBudget)
	defer cancel()
	pushes, err := stream.observations.Observe(ctx, options)
	if err != nil {
		return application.ReplayResult{}
	}
	result := application.ReplayResult{Covered: true}
	for push := range pushes {
		switch push.Method {
		case port.PushGap, port.PushLocalGap:
			// 窗口不再覆盖：补得多少都不算数，调用方必须整份重拉。
			return application.ReplayResult{}
		case port.PushSynced:
			return result
		case port.PushEvent:
			if envelope, ok := eventOfPush(push); ok {
				result.Events = append(result.Events, envelope)
			}
		}
		if ctx.Err() != nil {
			return application.ReplayResult{}
		}
	}
	return result
}

// pump 把帧翻成应用事件交给 relay。
//
// 三种帧的处理口径（与板侧语义一一对应）：
//   - `event`：翻成 `application.Event`（载荷原样透传，不在这里解释）；
//   - `gap` / `local.gap`：**显著**投一条 `resync.required`，渲染层据此整份重拉——
//     不许当成普通事件跳过，否则界面会静默停在旧状态；
//   - `synced` / 其它：只是传输层信号，不投给渲染层。
func (stream *frameViewStream) pump(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case push, ok := <-stream.pushes:
			if !ok {
				return
			}
			switch push.Method {
			case port.PushGap, port.PushLocalGap:
				stream.emit(application.Event{
					ProtocolVersion: application.ProtocolVersion,
					Kind:            application.EventResyncRequired,
				})
			case port.PushEvent:
				if envelope, ok := eventOfPush(push); ok {
					stream.emit(envelope)
				}
			}
		}
	}
}

// emit 投递一条事件并把游标推进到它的 seq（游标只增不减）。
func (stream *frameViewStream) emit(envelope application.Event) {
	if envelope.Seq > stream.lastSeq {
		stream.lastSeq = envelope.Seq
	}
	if envelope.SessionID != "" {
		stream.lastSessionID = envelope.SessionID
	}
	select {
	case stream.events <- envelope:
	default:
		// 本地缓冲满：与板侧同一条纪律——丢最新、把缺口**显式**说出来。
		select {
		case stream.events <- application.Event{
			ProtocolVersion: application.ProtocolVersion,
			Kind:            application.EventResyncRequired,
		}:
		default:
		}
	}
}

// eventOfPush 把 `event` 帧解成应用事件。
//
// 解不出来返回 false（由调用方计入"无法解释的帧"）：`HostEvent` 已经是端口侧的
// 唯一解码口径，这里不再补一套宽松解析。
func eventOfPush(push port.Push) (application.Event, bool) {
	view, ok := push.HostEvent()
	if !ok {
		return application.Event{}, false
	}
	return application.Event{
		ProtocolVersion: application.ProtocolVersion,
		Seq:             push.Seq,
		DeliverySeq:     push.Seq,
		SessionID:       push.SessionID,
		Kind:            application.EventKind(view.Kind),
		Payload:         view.Payload,
	}, true
}
