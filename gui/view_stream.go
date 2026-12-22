package gui

// view_stream.go —— GUI 事件管道与**传输无关**的那一层（W2 片 2）。
//
// 背景：Bridge 的事件管道原本直接吃 `application.Subscription`——那是
// `kernel/event.Subscription`，**进程内活对象**：`<-chan Event` + 未导出的
// `replay/watermark/close` 闭包。W8 之后 GUI 也要跨进程，这个对象过不了线。
//
// 于是把管道需要的四格能力抽成 `viewStream`，唯一实现是 `frameViewStream`
// （吃 `<-chan port.Push`，也就是板的 `observer.register` 那一格）。
//
// 片 2 曾经并存过一份 `legacyViewStream`（包进程内 `application.Subscription`）：
// 那是为了让"换传输"和"换协议"分成两步落地。片 3 把它删了——两套游标语义并存
// 一天就漂移一天，而它靠的活对象在 split 形态根本过不了线。
//
// **`ReplayEvents` 的同步语义没有变**：渲染层的 `invoke("ReplayEvents", sinceSeq)` 今天
// 拿的是同步返回值。帧通道上做不到"同步重放"——所以 `frameViewStream.ReplaySince`
// 用 `FromCursor` **重注册一次**并排干 `replay … synced` 段，把结果同步交回。代价是
// 一次注册往返，但这条路径本来就是 C4 的补偿通道（跳号才走），不在热路径上。

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"time"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/boardview"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// boardStreamID 是板级事实在扇出器里的保留流键（与 application/hub 的
// boardStreamSessionID 同值：板级事件不属于任何会话时间线）。
const boardStreamID = "@board"

const (
	// replayRegistrationBudget 是"同步补取"那次一次性注册的时间上界。
	replayRegistrationBudget = 3 * time.Second
	// observerReleaseBudget 是 View 切换时注销旧观察者的上界。注销失败不阻塞
	// Bridge.Stop；下一次注册会拿到明确错误，而不是无限等待。
	observerReleaseBudget = 3 * time.Second
)

// viewStream 是 Bridge 事件管道需要的最小能力集。
//
// 四个方法逐个对着管道的真实用法：
//   - `Events`：relay 的取事件循环；
//   - `Watermark`：`catchUpRenderer` 判断"回执是否已追上投递"；
//   - `ReplaySince`：`ReplayEvents` 与 `catchUpRenderer` 的增量补取；
//   - `Ack`：把渲染层回执回给传输层（进程内是空操作，板上是 `observer.ack`）。
type viewStream interface {
	Events() <-chan protocol.Event
	Watermark() uint64
	ReplaySince(sinceSeq uint64) protocol.ReplayResult
	Ack(seq uint64)
	// Cursor 返回（事件归属会话，回执游标）：Bridge 维护每会话游标记忆用（B3c）。
	Cursor() (string, uint64)
	Close()
}

// frameViewStream 吃板侧帧通道（`observer.register` 那一格）。
type frameViewStream struct {
	observations port.Observations
	sessionID    string
	queueCap     int
	pushes       <-chan port.Push
	events       chan protocol.Event
	// cursorMu 保护下面两个游标：它们由 pump goroutine 写（emit），由
	// Bridge.catchUpRenderer / Bridge.AckEvents 从别的 goroutine 读（Watermark / Ack）。
	// 无锁读写会同时坏两件事：-race 直接报 DATA RACE；以及 catchUpRenderer 可能读到
	// 一个还没长大的游标，把"我这儿没有缺口"当成"渲染层已追上"，于是既不重推也不出
	// resync.required——补偿信号就此永久沉默（gui/bridge_events_test.go 的窗口淘汰
	// 用例曾因此在负载下间歇红）。
	cursorMu sync.Mutex
	// closeOnce 保证底层 pump 只被取消一次（relay 换代与 Bridge.Stop 可能都调 Close）。
	closeOnce sync.Once
	cancel    context.CancelFunc
	// opsMu 串行化"关闭旧流"与 ReplaySince 的一次性补取注册：单观察者传输上，
	// 旧流 Close 注销观察者的空窗里若被 ReplaySince 抢先注册，主订阅的 Observe
	// 就会被 ErrObserverTaken 拒绝，界面从此停在死流。closed 在 Close 开始时置位，
	// 关闭后的 ReplaySince 不再尝试注册。
	opsMu  sync.Mutex
	closed bool
	// lastSessionID 是最近一条交给上层的事件所属会话：`observer.ack` 的游标是
	// **按会话**记的，所以 ack 用它而不是注册时的筛选值（草稿期筛选值是空串）。
	lastSessionID string
	// lastSeq 是本流已交给上层的最大 seq（帧通道上没有"订阅内 delivery_seq"，
	// 用板的 seq 当游标：它单调递增，渲染层按它去重同样成立）。
	lastSeq uint64
}

// openFrameViewStream 注册一个观察者并按会话筛选，返回帧流。
//
// fromCursor 是本会话记忆中的回执游标（B3c）：非零时板按 per-session 游标补播
// 重放环，"关旧订阅 → 建新订阅"之间的空窗由此闭合；0 = 无记忆（首次打开），
// 与旧行为一致。
//
// queueCap 同时用作板侧队列容量与本地转发缓冲：两个容量都设成"渲染层一次能追上的
// 量"，队满由板推 `gap`（或本地塞 `local.gap`），上层据此整份重拉快照。
func openFrameViewStream(ctx context.Context, observations port.Observations, sessionID string, queueCap int, fromCursor uint64) (viewStream, error) {
	if queueCap < 1 {
		queueCap = 1
	}
	options := port.ObservationOptions{Kind: "gui", QueueCap: queueCap, FromCursor: fromCursor}
	if sessionID != "" {
		// @board 是板级事实保留流（deleted/evicted/resumed）：GUI 必须收得到，
		// 否则别的会话被删除/淘汰时本前端的会话条目与本地缓存永远不知道要清。
		options.SessionIDs = []string{sessionID, boardStreamID}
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
		events:       make(chan protocol.Event, queueCap),
		cancel:       cancel,
	}
	go stream.pump(streamContext)
	return stream, nil
}

func (stream *frameViewStream) Events() <-chan protocol.Event { return stream.events }

func (stream *frameViewStream) Watermark() uint64 {
	stream.cursorMu.Lock()
	defer stream.cursorMu.Unlock()
	return stream.lastSeq
}

// Ack 把渲染层回执回给板（`observer.ack`）：板据此释放重放窗口。
func (stream *frameViewStream) Ack(seq uint64) {
	sessionID, _ := stream.Cursor()
	if sessionID == "" {
		// 连归属都没有（草稿期空会话 + 事件也没带 session）：没有可记的游标。
		// 不编一个空键回给板——那会让板的游标表里多一条无主记录。
		return
	}
	_ = stream.observations.Ack(context.Background(), map[string]uint64{sessionID: seq})
}

// Cursor 返回本流最近归属的会话与其回执游标（B3c）：Bridge 据此维护每会话
// 游标记忆，重订阅时作为 FromCursor 带回。会话键与 Ack 同一口径：优先最近一条
// 事件所属会话，草稿期回退注册筛选值。
func (stream *frameViewStream) Cursor() (string, uint64) {
	stream.cursorMu.Lock()
	defer stream.cursorMu.Unlock()
	sessionID := stream.lastSessionID
	if sessionID == "" {
		sessionID = stream.sessionID
	}
	return sessionID, stream.lastSeq
}

func (stream *frameViewStream) Close() {
	stream.closeOnce.Do(func() {
		stream.cancel()
		stream.opsMu.Lock()
		stream.closed = true
		stream.opsMu.Unlock()
		// hubclient 一条连接只允许一个观察者。视图切换必须先注销旧 filter，
		// 否则下一次 observer.register 会被 ErrObserverTaken 拒绝，新订阅永远
		// 不会建立，界面只能停留在最后一次快照。
		releaser, ok := stream.observations.(interface {
			Unobserve(context.Context) error
		})
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), observerReleaseBudget)
		defer cancel()
		if err := releaser.Unobserve(ctx); err != nil {
			log.Printf("seelex: observer.unregister 失败：%v", err)
		}
	})
}

// ReplaySince 同步补取：重注册一次（带 FromCursor），排干 `replay … synced` 段。
//
// 补不齐（收到 `gap`）时 `Covered=false`——上层必须整份重拉快照，这一点与
// `legacyViewStream` 的口径完全一致。
func (stream *frameViewStream) ReplaySince(sinceSeq uint64) protocol.ReplayResult {
	options := port.ObservationOptions{Kind: "gui.replay", QueueCap: stream.queueCap, FromCursor: sinceSeq}
	if stream.sessionID != "" {
		options.SessionIDs = []string{stream.sessionID}
	}
	// 补取是一次性注册：3 秒上界，超时就判"补不齐"（宁可让渲染层整份重拉，
	// 也不让这条补偿路径把 Wails 调用挂住）。
	ctx, cancel := context.WithTimeout(context.Background(), replayRegistrationBudget)
	defer cancel()
	stream.opsMu.Lock()
	if stream.closed {
		stream.opsMu.Unlock()
		return protocol.ReplayResult{Covered: true}
	}
	pushes, err := stream.observations.Observe(ctx, options)
	stream.opsMu.Unlock()
	if err != nil {
		// 补取注册失败 ≠ 丢帧。真实传输一条连接只允许一个观察者（hubclient
		// 本地就拒绝第二次 `observer.register`），主观察者健在时**不存在可同步
		// 补取的窗口**；事件本来就走这条在途流，回执落后只是延迟。
		//
		// 这里返回 Covered=true（0 条）而不是空结果：空结果 = Covered=false，
		// 会被上层判成"窗口补不齐"并投 resync.required（用户看到每次发消息都
		// 整页刷新）。真缺口仍由板侧 `gap` 帧表达（pump 直接投 resync.required），
		// 不靠这条补偿路径猜测。
		return protocol.ReplayResult{Covered: true}
	}
	result := protocol.ReplayResult{Covered: true}
	for {
		select {
		case <-ctx.Done():
			return protocol.ReplayResult{}
		case push, ok := <-pushes:
			if !ok {
				return result
			}
			switch push.Method {
			case port.PushGap, port.PushLocalGap:
				// 窗口不再覆盖：补得多少都不算数，调用方必须整份重拉。
				return protocol.ReplayResult{}
			case port.PushSynced:
				return result
			case port.PushEvent, port.PushBoardEvent, port.PushReplay:
				// 板侧补播是一**批**事件：不展开就等于把"重放观察者"做成了空操作
				// （重拨/切会话后的补播事件全部丢失）。实时帧与重放条目共用
				// eventsOfPush 这一份投影。
				result.Events = append(result.Events, eventsOfPush(push)...)
			}
		}
	}
}

// pump 把帧翻成应用事件交给 relay。
//
// 三种帧的处理口径（与板侧语义一一对应）：
//   - `event`：翻成 `protocol.Event`（载荷原样透传，不在这里解释）；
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
			if boardview.IsGapPush(push) {
				stream.emit(protocol.Event{
					ProtocolVersion: protocol.ProtocolVersion,
					Kind:            protocol.EventResyncRequired,
				})
				continue
			}
			for _, envelope := range eventsOfPush(push) {
				stream.emit(envelope)
			}
		}
	}
}

// emit 投递一条事件并把游标推进到它的 seq（游标只增不减）。
func (stream *frameViewStream) emit(envelope protocol.Event) {
	stream.advanceCursor(envelope)
	select {
	case stream.events <- envelope:
	default:
		// 本地缓冲满：与板侧同一条纪律——丢最新、把缺口**显式**说出来。
		select {
		case stream.events <- protocol.Event{
			ProtocolVersion: protocol.ProtocolVersion,
			Kind:            protocol.EventResyncRequired,
		}:
		default:
		}
	}
}

// advanceCursor 推进游标（cursorMu 保护；见字段注释）。
//
// 板级事件（board.event，@board 保留流）的 Seq 来自**另一条流**，绝不能混进
// 会话游标：它会让 Watermark 虚高、把旧会话高水位记进 sessionCursors，重订阅时
// 带着错误 FromCursor 回板，渲染层回执被当成重复吞掉——多会话运行一段时间后
// 前端不再更新。它们只透传给渲染层触发重读快照，不参与会话游标/回执。
func (stream *frameViewStream) advanceCursor(envelope protocol.Event) {
	if envelope.Kind == protocol.EventBoardEvent || envelope.SessionID == boardStreamID {
		return
	}
	stream.cursorMu.Lock()
	defer stream.cursorMu.Unlock()
	if envelope.Seq > stream.lastSeq {
		stream.lastSeq = envelope.Seq
	}
	if envelope.SessionID != "" {
		stream.lastSessionID = envelope.SessionID
	}
}

// eventOfPush 把 `event` 帧解成应用事件。
//
// 解不出来返回 false（由调用方计入"无法解释的帧"）：`HostEvent` 已经是端口侧的
// 唯一解码口径，这里不再补一套宽松解析。
func eventOfPush(push port.Push) (protocol.Event, bool) {
	projected, ok := boardview.EventOfPush(push)
	if !ok {
		return protocol.Event{}, false
	}
	return protocol.Event{
		ProtocolVersion: protocol.ProtocolVersion,
		Seq:             projected.Seq,
		DeliverySeq:     projected.DeliverySeq,
		Revision:        projected.Revision,
		RequestID:       projected.RequestID,
		SessionID:       projected.SessionID,
		Kind:            protocol.EventKind(projected.Kind),
		Payload:         projected.Payload,
	}, true
}

// eventsOfPush 把一条推送帧投影成前端事件（**唯一**投影点）。
//
// 实时 pump 与 replay 展开共用它：重放条目携带的就是原始 EventParams 的
// Kind（push 种类：event / board_event / …）与 Payload，必须按原 push 方法
// 走同一份投影，绝不能把 push 种类直接当成宿主事件 kind。
func eventsOfPush(push port.Push) []protocol.Event {
	switch push.Method {
	case port.PushEvent:
		if envelope, ok := eventOfPush(push); ok {
			return []protocol.Event{envelope}
		}
	case port.PushBoardEvent:
		if envelope, ok := boardEventOfPush(push); ok {
			return []protocol.Event{envelope}
		}
	case port.PushReplay:
		return replayEventsOf(push)
	}
	return nil
}

// replayEventsOf 把一条 `replay` 帧展开成逐条应用事件。
//
// 载荷形状是扇出器的 `ReplayParams`：`events` 是**扁平的** EventParams（kind
// 是 push 种类、payload 是该种类推送的原始载荷）。把每条还原成与实时帧同形的
// Push 后交给 eventsOfPush——投影仍只有那一份，避免 replay 路径长出第二套
// payload 解释（application 信封的解包、板级事件的 @board 剥离都一样）。
func replayEventsOf(push port.Push) []protocol.Event {
	var params struct {
		SessionID string `json:"session_id"`
		Events    []struct {
			SessionID string          `json:"session_id"`
			Seq       uint64          `json:"seq"`
			Kind      string          `json:"kind"`
			Payload   json.RawMessage `json:"payload"`
		} `json:"events"`
	}
	if len(push.Params) == 0 || json.Unmarshal(push.Params, &params) != nil {
		return nil
	}
	events := make([]protocol.Event, 0, len(params.Events))
	for _, entry := range params.Events {
		sessionID := entry.SessionID
		if sessionID == "" {
			sessionID = params.SessionID
		}
		body, err := json.Marshal(struct {
			Payload json.RawMessage `json:"payload"`
		}{Payload: entry.Payload})
		if err != nil {
			continue
		}
		replayed := port.Push{Method: entry.Kind, SessionID: sessionID, Seq: entry.Seq, Params: body}
		events = append(events, eventsOfPush(replayed)...)
	}
	return events
}

// unavailableViewStream 是"事件通道注册失败"时的死流。
//
// 它只做一件事：向上层推**一次** `resync.required`，然后安静。为什么不是直接返回 nil
// 或关通道——那会让 relay 退出，界面既不报错也不更新，是最难查的一种坏法。推一条
// resync.required 至少让渲染层整份重拉快照、把界面钉在"这是快照态"上，而不是假装还在实时。
type unavailableViewStream struct {
	events chan protocol.Event
	once   sync.Once
}

// newUnavailableViewStream 交回死流；reason 只用于日志（调用方负责说出来）。
func newUnavailableViewStream(reason error) viewStream {
	stream := &unavailableViewStream{events: make(chan protocol.Event, 1)}
	stream.events <- protocol.Event{
		ProtocolVersion: protocol.ProtocolVersion,
		Kind:            protocol.EventResyncRequired,
	}
	_ = reason
	return stream
}

func (stream *unavailableViewStream) Events() <-chan protocol.Event { return stream.events }
func (stream *unavailableViewStream) Watermark() uint64             { return 0 }

// ReplaySince 永远补不齐：没有事件通道就没有窗口，调用方必须整份重拉。
func (stream *unavailableViewStream) ReplaySince(uint64) protocol.ReplayResult {
	return protocol.ReplayResult{}
}

func (stream *unavailableViewStream) Ack(uint64) {}
func (stream *unavailableViewStream) Close()     { stream.once.Do(func() {}) }

// Cursor 死流没有归属也没有游标：空键让 Bridge 的游标记忆跳过它。
func (stream *unavailableViewStream) Cursor() (string, uint64) { return "", 0 }

// boardEventOfPush 把 `board_event` 帧翻成应用事件（Kind="board.event"）：
// payload 原样透传（{kind:"deleted"|"evicted"|"resumed", session_id, ...}），
// SessionID 取载荷里的真实会话键（不是 @board 保留流键），供渲染层与
// Bridge 的本地缓存清理按会话定位。
func boardEventOfPush(push port.Push) (protocol.Event, bool) {
	var params struct {
		Payload json.RawMessage `json:"payload"`
	}
	if len(push.Params) == 0 || json.Unmarshal(push.Params, &params) != nil || len(params.Payload) == 0 {
		return protocol.Event{}, false
	}
	var payload struct {
		Kind      string `json:"kind"`
		SessionID string `json:"session_id"`
	}
	if json.Unmarshal(params.Payload, &payload) != nil || payload.Kind == "" {
		return protocol.Event{}, false
	}
	return protocol.Event{
		ProtocolVersion: protocol.ProtocolVersion,
		Seq:             push.Seq,
		DeliverySeq:     push.Seq,
		SessionID:       payload.SessionID,
		Kind:            protocol.EventBoardEvent,
		Payload:         params.Payload,
	}, true
}
