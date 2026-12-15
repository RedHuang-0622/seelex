package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是控制板的**推送面**（wi-p1-push）：观察者模型，不是"客户端来问"。
//
// 三条纪律（实施规格 §1 D15）：
//  1. **按会话保序**：每会话单调 seq；seq 分配与入队在同一个临界区里，并发
//     Publish 也不会让两个观察者看到彼此不同的顺序。多观察者各自独立游标，
//     同一事件向 N 个观察者各投一次（跨观察者不去重：去重是客户端的活）。
//  2. **背压丢最新**：观察者队列满 → 丢弃**当前**事件并推 gap。绝不丢最旧：
//     丢最旧会在观察者那里造出中间空洞，而中间空洞无法用"下一个 seq"表达。
//     连续超限二轮 → 关掉实时流（terminal gap + 自动注销），要求重注册。
//  3. **重连 replay→synced**：from_cursor 之后的补播先入队，然后 synced。
//     本文件没有任何定时器/扫描循环——事件驱动，阻塞等待通知（Next）。
//
// 依赖方向不变：application/hub → contract/hub。

// 推送面的判据（Go 侧 sentinel，不进 13 个协议错误码）。
var (
	// ErrObserverClosed 表示观察者流已关闭（注销、或 terminal gap 之后）。
	ErrObserverClosed = errors.New("hub: observer stream closed")
	// ErrUnknownPushKind 表示推送种类不在 event/session_state/board_event 内。
	// 静默跳过会让"发错种类"变成"对面永远收不到"，所以显式拒绝。
	ErrUnknownPushKind = errors.New("hub: unknown push kind")
	// ErrEventSeqAssigned 表示调用方自己填了 seq：seq 只能由扇出器分配，
	// 否则同一会话的单调性就交给调用方了。
	ErrEventSeqAssigned = errors.New("hub: event seq is assigned by the fanout")
)

// 推送种类（＝推送帧的方法名，逐字对应 contract/hub 的方法常量）。
const (
	PushKindEvent        = contracthub.MethodEvent
	PushKindSessionState = contracthub.MethodSessionState
	PushKindBoardEvent   = contracthub.MethodBoardEvent
)

// gap 的 reason 取值。
const (
	// GapReasonQueueFull：观察者队列满，丢了最新事件（D15）。
	GapReasonQueueFull = "queue_full"
	// GapReasonReplayTruncated：重播环已经滚过 from_cursor，早期历史取不回来了。
	GapReasonReplayTruncated = "replay_truncated"
)

// gap 的 resync 取值：告诉驱动下一步该做什么（不猜）。
const (
	ResyncReconnect = "reconnect"
	ResyncReplay    = "replay"
)

const (
	// DefaultQueueCap 是观察者未显式指定时的队列容量（有界，不允许无界）。
	DefaultQueueCap = 64
	// DefaultReplayCap 是每会话重播环的容量。重播环是**桥**不是存档：
	// 超过它的历史由 gap(replay_truncated) 明说取不回来，绝不假装补全。
	DefaultReplayCap = 1024
	// DefaultReplayBytesCap 是每会话重播环保留事件 payload 的总字节预算。
	// 条数上限与字节预算同时生效，任一超限都按最旧淘汰。
	DefaultReplayBytesCap = 4 << 20
	// MaxOverflowRounds 是"连续超限"阈值：第二轮即关实时流（D15）。
	MaxOverflowRounds = 2
)

// PushKinds 返回全部推送种类（event / session_state / board_event）。
func PushKinds() []string {
	return []string{PushKindEvent, PushKindSessionState, PushKindBoardEvent, contracthub.MethodPolicyChanged}
}

// IsPushKind 判断是否是可推送的种类。
func IsPushKind(kind string) bool {
	switch kind {
	case PushKindEvent, PushKindSessionState, PushKindBoardEvent, contracthub.MethodPolicyChanged:
		return true
	default:
		return false
	}
}

// Event 是宿主 append 出来的一条事件（扇出单位）。
//
// Seq 由 Fanout.Publish 分配：每会话从 1 开始单调递增。调用方填了非零 seq 会被
// 显式拒绝——两个写者各自编号就等于没有编号。
type Event struct {
	SessionID   string
	ProjectRoot string
	Seq         uint64
	SourceSeq   uint64
	Kind        string
	At          time.Time
	Payload     json.RawMessage
}

// Validate 校验事件形状。
func (e Event) Validate() error {
	if strings.TrimSpace(e.SessionID) == "" {
		return fmt.Errorf("hub: event: %w", contracthub.ErrMissingSessionID)
	}
	if !IsPushKind(e.Kind) {
		return fmt.Errorf("hub: event kind=%q: %w", e.Kind, ErrUnknownPushKind)
	}
	if e.Seq != 0 {
		return fmt.Errorf("hub: event seq=%d: %w", e.Seq, ErrEventSeqAssigned)
	}
	return nil
}

// EventParams 是 `event` / `session_state` / `board_event` 帧的 params 形状。
type EventParams struct {
	SessionID string `json:"session_id"`
	Seq       uint64 `json:"seq"`
	// SourceSeq points at the durable transcript row represented by this live
	// notification. Zero means the notification has no durable counterpart.
	SourceSeq uint64          `json:"source_seq,omitempty"`
	Kind      string          `json:"kind"`
	At        string          `json:"at,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

// Params 把事件转成线上形状（payload 只读共享：事件一旦发布即不可变，
// 仅由 JSON 编码读取，避免每次扇出复制一份字节切片）。
func (e Event) Params() EventParams {
	params := EventParams{SessionID: e.SessionID, Seq: e.Seq, SourceSeq: e.SourceSeq, Kind: e.Kind}
	if !e.At.IsZero() {
		params.At = e.At.UTC().Format(time.RFC3339Nano)
	}
	if len(e.Payload) > 0 {
		params.Payload = e.Payload
	}
	return params
}

// GapParams 是 `gap` 帧的 params 形状（**这就是对驱动的承诺**）：
//
//	{"session_id":"s-1","from_seq":7,"to_seq":9,"dropped":3,"cursor":6,
//	 "reason":"queue_full","resync":"reconnect","terminal":false}
//
// from_seq..to_seq 是**被丢弃**的 seq 闭区间；cursor 是观察者最后确认的 seq，
// 驱动据此带 from_cursor=cursor 重连即可拿到不重复的补播。
type GapParams struct {
	SessionID string `json:"session_id"`
	FromSeq   uint64 `json:"from_seq"`
	ToSeq     uint64 `json:"to_seq"`
	Dropped   uint64 `json:"dropped"`
	Cursor    uint64 `json:"cursor"`
	Reason    string `json:"reason"`
	Resync    string `json:"resync"`
	// Terminal=true 表示实时流已关闭：这条 gap 之后不会再有帧，必须重注册。
	Terminal bool `json:"terminal,omitempty"`
}

// ReplayParams 是 `replay` 帧的 params 形状：一次补播一个会话。
type ReplayParams struct {
	SessionID string `json:"session_id"`
	FromSeq   uint64 `json:"from_seq"`
	ToSeq     uint64 `json:"to_seq"`
	Count     int    `json:"count"`
	// Truncated=true 表示 from_cursor 之前的一段已经被重播环滚掉，
	// 本条 replay 之前一定已经发过 gap(replay_truncated)。
	Truncated bool          `json:"truncated,omitempty"`
	Events    []EventParams `json:"events"`
}

// SyncedParams 是 `synced` 帧的 params 形状：补播结束，进入实时流。
//
// Cursors 的语义是"该会话已经投递到哪"，驱动可以据此对齐 UI，不必再算。
type SyncedParams struct {
	Cursors  map[string]uint64 `json:"cursors"`
	Sessions []string          `json:"sessions"`
}

// PushFrame 是板 → 驱动的一条推送（方法名 + 参数）。
//
// 它刻意不直接是 contract/hub.Frame：推送是"板 → 驱动"方向的帧，构造时由
// ContractFrame 统一走 NewRequestFrame（未知方法名在那里被拒绝）。
type PushFrame struct {
	Method string
	Params any
}

// ContractFrame 把推送转成可直接写出的协议帧。
func (p PushFrame) ContractFrame(id string) (contracthub.Frame, error) {
	return contracthub.NewRequestFrame(id, p.Method, p.Params)
}

// FanoutOptions 是一次扇出器装配的输入。
type FanoutOptions struct {
	// Registry 是观察者登记表；nil 表示用 NewMemoryObservers()。
	Registry ObserverRegistry
	// ReplayCap 是每会话重播环容量；<=0 取 DefaultReplayCap。
	ReplayCap int
	// ReplayBytesCap 是每会话重播环保留事件 payload 的总字节预算；
	// <=0 取 DefaultReplayBytesCap。
	ReplayBytesCap int
	// Now 可注入时钟（测试时间戳用）；nil 用 time.Now。
	Now func() time.Time
}

// Fanout 是观察者注册表 + 每会话 event lane。
//
// f.mu 只保护注册表边界：Register 持写锁建立 backlog 并登记观察者，Publish
// 持读锁取出 lane 后只锁该会话。不同会话因此不共享 seq/重播环锁；同一会话
// 的分配 seq、落环、入队仍在一个 lane 临界区内完成。
type Fanout struct {
	registry       ObserverRegistry
	replayCap      int
	replayBytesCap int
	now            func() time.Time

	mu        sync.RWMutex
	sessions  map[string]*sessionStream
	observers map[string]*observerStream
}

// sessionStream 是一个会话的推送状态。
type sessionStream struct {
	mu          sync.Mutex
	next        uint64 // 下一条事件的 seq
	projectRoot string
	ring        []Event // 重播环（同时受 replayCap 条数与 replayBytesCap 字节预算约束）
	ringBytes   int     // ring 内事件 payload 字节总和
}

// observerStream 是一个观察者的运行态：重播/同步 backlog + 有界实时队列 + gap 屏障。
type observerStream struct {
	mu          sync.Mutex
	observation contracthub.Observation
	queueCap    int

	backlog []PushFrame // 注册/重连时一次性生成（replay/synced），先于实时队列
	queue   []PushFrame // 实时事件，长度 <= queueCap

	gap            *GapParams // 屏障：队列排空后才发，期间新事件一律记进 gap
	overflowStreak int        // 连续超限轮次；成功入队即清零

	closing bool // 已判定关流（terminal gap 等待被读走）
	closed  bool

	wake chan struct{} // 容量 1 的"有货"信号
	done chan struct{} // 关闭广播
}

// NewFanout 装配一个扇出器。
func NewFanout(opts FanoutOptions) *Fanout {
	if opts.Registry == nil {
		opts.Registry = NewMemoryObservers()
	}
	if opts.ReplayCap <= 0 {
		opts.ReplayCap = DefaultReplayCap
	}
	if opts.ReplayBytesCap <= 0 {
		opts.ReplayBytesCap = DefaultReplayBytesCap
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Fanout{
		registry:       opts.Registry,
		replayCap:      opts.ReplayCap,
		replayBytesCap: opts.ReplayBytesCap,
		now:            opts.Now,
		sessions:       make(map[string]*sessionStream),
		observers:      make(map[string]*observerStream),
	}
}

// Registry 交出底层登记表（测试/运维读表用；推送状态仍在 Fanout 里）。
func (f *Fanout) Registry() ObserverRegistry { return f.registry }

// LastSeq 返回某会话最近分配的 seq（0 表示还没有事件）。
func (f *Fanout) LastSeq(sessionID string) uint64 {
	f.mu.RLock()
	stream, ok := f.sessions[sessionID]
	f.mu.RUnlock()
	if !ok {
		return 0
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.next
}

// SeedSeq 把某会话的推送 seq 起点抬到盘上事实（冷启动索引重建时调用）。
//
// 为什么需要它：seq 只活在本进程内存里，hub 重启就从 1 重新开始，而观察者
// 手里的游标仍停在上一次的最大 seq——按 (session_id,seq) 去重会把重启后的
// **新**事件当成旧事件丢掉。把起点抬到已落盘最大值，新事件才严格更大。
//
// 纪律：只抬不降（lastSeq <= 当前值 = 无操作）。降序会让已经发出去的号被
// 第二次使用，那比不灌更糟。重播环不在这里伪造：重启后没有可补的历史，
// 补播能力由 replay_truncated 明说（见 buildBacklogLocked）。
func (f *Fanout) SeedSeq(sessionID string, lastSeq uint64) {
	if f == nil || sessionID == "" || lastSeq == 0 {
		return
	}
	f.mu.Lock()
	if f.sessions == nil {
		f.sessions = make(map[string]*sessionStream)
	}
	stream, ok := f.sessions[sessionID]
	if !ok {
		stream = &sessionStream{}
		f.sessions[sessionID] = stream
	}
	f.mu.Unlock()
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if lastSeq > stream.next {
		stream.next = lastSeq
	}
}

// Subscription 是一条观察者订阅（驱动侧句柄）。
//
// 交付是**拉**：Publish 直接把帧推进有界队列，Next 取走；没有后台 goroutine，
// 因此断线只要 Close（服务器在连接结束时调用它），观察者表立刻归零。
type Subscription struct {
	fanout *Fanout
	id     string
}

// ObserverID 返回观察者 ID。
func (s *Subscription) ObserverID() string { return s.id }

// Next 取下一条推送；没有货时阻塞等待（不是轮询）。
//
// 顺序恒为：backlog（replay/synced）→ 实时队列 → gap 屏障。
func (s *Subscription) Next(ctx context.Context) (PushFrame, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	f := s.fanout
	for {
		f.mu.RLock()
		stream, ok := f.observers[s.id]
		f.mu.RUnlock()
		if !ok {
			return PushFrame{}, ErrObserverClosed
		}
		stream.mu.Lock()
		if len(stream.backlog) > 0 {
			frame := stream.backlog[0]
			stream.backlog = stream.backlog[1:]
			stream.mu.Unlock()
			return frame, nil
		}
		if len(stream.queue) > 0 {
			frame := stream.queue[0]
			stream.queue = stream.queue[1:]
			stream.mu.Unlock()
			return frame, nil
		}
		if stream.gap != nil {
			gap := *stream.gap
			stream.gap = nil
			// cursor 在**发出时**填：它是观察者最近一次 ack 的位置，
			// 在 gap 产生到被读走之间还可能前进（观察者正在读）。
			gap.Cursor = stream.observation.Cursors[gap.SessionID]
			terminal := gap.Terminal
			stream.mu.Unlock()
			if terminal {
				// terminal gap 是最后一帧：流随之关闭，观察者表立即清零。
				if err := f.Unregister(context.Background(), s.id); err != nil {
					return PushFrame{}, err
				}
			}
			return PushFrame{Method: contracthub.MethodGap, Params: gap}, nil
		}
		if stream.closed {
			stream.mu.Unlock()
			return PushFrame{}, ErrObserverClosed
		}
		wake, done := stream.wake, stream.done
		stream.mu.Unlock()
		select {
		case <-wake:
		case <-done:
		case <-ctx.Done():
			return PushFrame{}, ctx.Err()
		}
	}
}

// Close 注销这条订阅（幂等）。连接断开时必须调用：残留观察者会让板一直往
// 一个没人读的队列里丢事件。
func (s *Subscription) Close() error {
	return s.fanout.Unregister(context.Background(), s.id)
}

// Register 登记观察者并按 from_cursor 生成 replay/synced backlog。
func (f *Fanout) Register(ctx context.Context, observation contracthub.Observation) (*Subscription, error) {
	if err := observation.Validate(); err != nil {
		return nil, err
	}
	observation = observation.Clone()
	if observation.QueueCap <= 0 {
		observation.QueueCap = DefaultQueueCap
	}
	if observation.FromCursor > 0 {
		// 重连声明的游标就是"已确认到哪"：落进登记表，gap 的 cursor 才有意义。
		if observation.Cursors == nil {
			observation.Cursors = make(map[string]uint64)
		}
		f.mu.RLock()
		for sessionID := range f.sessions {
			if observation.Cursors[sessionID] < observation.FromCursor {
				observation.Cursors[sessionID] = observation.FromCursor
			}
		}
		f.mu.RUnlock()
	}
	if err := f.registry.Register(ctx, observation); err != nil {
		return nil, err
	}
	stream := &observerStream{
		observation: observation,
		queueCap:    observation.QueueCap,
		wake:        make(chan struct{}, 1),
		done:        make(chan struct{}),
	}
	f.mu.Lock()
	f.observers[observation.ObserverID] = stream
	f.buildBacklogLocked(stream)
	f.mu.Unlock()
	return &Subscription{fanout: f, id: observation.ObserverID}, nil
}

// buildBacklogLocked 生成重连补播与 synced。必须在持有 f.mu 时调用，
// 这样"注册那一刻的边界"是确定的：backlog 之后才有实时事件入队。
func (f *Fanout) buildBacklogLocked(stream *observerStream) {
	observation := stream.observation
	cursors := make(map[string]uint64, len(f.sessions))
	sessionIDs := make([]string, 0, len(f.sessions))
	for sessionID := range f.sessions {
		sessionIDs = append(sessionIDs, sessionID)
	}
	sort.Strings(sessionIDs)

	for _, sessionID := range sessionIDs {
		log := f.sessions[sessionID]
		log.mu.Lock()
		if !observation.Filter.Matches(sessionID, log.projectRoot) {
			log.mu.Unlock()
			continue
		}
		// 补播起点是**每会话**游标：两个会话各自确认到哪就各补各的缺口。
		// 该会话没有登记过游标时才退回全局 from_cursor（旧驱动只报全局值）。
		cursor := observation.Cursors[sessionID]
		if cursor == 0 {
			cursor = observation.FromCursor
		}
		delivered := cursor
		if cursor > 0 && len(log.ring) > 0 {
			oldest := log.ring[0].Seq
			if oldest > cursor+1 {
				// 重播环已经滚过去了：先明说丢了哪一段，再补能补的。
				stream.backlog = append(stream.backlog, PushFrame{
					Method: contracthub.MethodGap,
					Params: GapParams{
						SessionID: sessionID,
						FromSeq:   cursor + 1,
						ToSeq:     oldest - 1,
						Dropped:   oldest - 1 - cursor,
						Cursor:    cursor,
						Reason:    GapReasonReplayTruncated,
						Resync:    ResyncReplay,
					},
				})
			}
		}
		if cursor > 0 {
			replayed := make([]EventParams, 0, len(log.ring))
			var fromSeq, toSeq uint64
			for _, event := range log.ring {
				if event.Seq <= cursor || !observation.Subscribes(event.Kind) {
					continue
				}
				if fromSeq == 0 {
					fromSeq = event.Seq
				}
				toSeq = event.Seq
				replayed = append(replayed, event.Params())
			}
			if len(replayed) > 0 {
				stream.backlog = append(stream.backlog, PushFrame{
					Method: contracthub.MethodReplay,
					Params: ReplayParams{
						SessionID: sessionID,
						FromSeq:   fromSeq,
						ToSeq:     toSeq,
						Count:     len(replayed),
						Truncated: len(log.ring) > 0 && log.ring[0].Seq > cursor+1,
						Events:    replayed,
					},
				})
				delivered = toSeq
			}
		}
		cursors[sessionID] = delivered
		log.mu.Unlock()
	}

	synced := SyncedParams{Cursors: cursors, Sessions: sessionIDs}
	stream.backlog = append(stream.backlog, PushFrame{Method: contracthub.MethodSynced, Params: synced})
}

// Publish 分配 seq 并扇出。返回带 seq 的事件。
func (f *Fanout) Publish(ctx context.Context, event Event) (Event, error) {
	if err := ctx.Err(); err != nil {
		return Event{}, err
	}
	if err := event.Validate(); err != nil {
		return Event{}, err
	}
	f.mu.RLock()
	log := f.sessions[event.SessionID]
	if log == nil {
		f.mu.RUnlock()
		f.mu.Lock()
		log = f.sessions[event.SessionID]
		if log == nil {
			log = &sessionStream{}
			f.sessions[event.SessionID] = log
		}
		f.mu.Unlock()
		f.mu.RLock()
	}
	log.mu.Lock()
	if event.ProjectRoot != "" {
		log.projectRoot = event.ProjectRoot
	}
	log.next++
	event.Seq = log.next
	if event.At.IsZero() {
		event.At = f.now().UTC()
	}
	log.push(f.replayCap, f.replayBytesCap, event)

	var eventParams EventParams
	var paramsReady bool
	for _, stream := range f.observers {
		stream.mu.Lock()
		if stream.closed || stream.closing {
			stream.mu.Unlock()
			continue
		}
		observation := stream.observation
		if !observation.Filter.Matches(event.SessionID, log.projectRoot) {
			stream.mu.Unlock()
			continue
		}
		if !observation.Subscribes(event.Kind) {
			stream.mu.Unlock()
			continue
		}
		if !paramsReady {
			eventParams = event.Params()
			paramsReady = true
		}
		frame := PushFrame{Method: event.Kind, Params: eventParams}
		stream.enqueueLocked(event.SessionID, event.Seq, frame)
		stream.mu.Unlock()
	}
	log.mu.Unlock()
	f.mu.RUnlock()
	return event, nil
}

// push 把事件写进重播环（超出容量或 payload 总字节预算时丢最旧：重播环是桥，
// 不是账本）。条数上限与字节预算同时生效，幂等复用同一套最旧淘汰与后续
// replay_truncated/Truncated 语义。单条事件本身超过字节预算时仍保留最新一条：
// 环变空会让最新 seq 在重播时静默丢失，而保留下来的内存仍以该条为界有界。
func (s *sessionStream) push(countCap, bytesCap int, event Event) {
	s.ring = append(s.ring, event)
	s.ringBytes += len(event.Payload)
	drop := 0
	for drop < len(s.ring)-1 &&
		((countCap > 0 && len(s.ring)-drop > countCap) || (bytesCap > 0 && s.ringBytes > bytesCap)) {
		s.ringBytes -= len(s.ring[drop].Payload)
		drop++
	}
	if drop == 0 {
		return
	}
	copy(s.ring, s.ring[drop:])
	for i := len(s.ring) - drop; i < len(s.ring); i++ {
		// 清零尾部，避免底层数组继续引用被淘汰事件的 payload 字节。
		s.ring[i] = Event{}
	}
	s.ring = s.ring[:len(s.ring)-drop]
}

// enqueueLocked 是背压的唯一落点（调用方持有 f.mu）。
func (o *observerStream) enqueueLocked(sessionID string, seq uint64, frame PushFrame) {
	if o.closed || o.closing {
		return
	}
	if o.gap != nil {
		// 屏障在：新事件不得越过 gap 入队，否则客户端看到的顺序是
		// "gap 之前还有比自己更新的 seq"。按再一次超限计。
		o.extendGapLocked(seq)
		return
	}
	if len(o.queue) < o.queueCap {
		o.queue = append(o.queue, frame)
		o.overflowStreak = 0
		o.signalLocked()
		return
	}
	o.gap = &GapParams{
		SessionID: sessionID,
		FromSeq:   seq,
		ToSeq:     seq,
		Dropped:   1,
		Cursor:    o.observation.Cursors[sessionID],
		Reason:    GapReasonQueueFull,
		Resync:    ResyncReconnect,
	}
	o.overflowLocked()
}

func (o *observerStream) extendGapLocked(seq uint64) {
	if o.gap == nil {
		return
	}
	if seq > o.gap.ToSeq {
		o.gap.ToSeq = seq
		o.gap.Dropped++
	}
	o.overflowLocked()
}

// overflowLocked 记录一次超限；第二轮超限即关实时流（terminal gap）。
func (o *observerStream) overflowLocked() {
	o.overflowStreak++
	if o.gap != nil && o.overflowStreak >= MaxOverflowRounds {
		o.gap.Terminal = true
		o.gap.Resync = ResyncReconnect
		o.closing = true
	}
	o.signalLocked()
}

func (o *observerStream) signalLocked() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

// Ack 推进观察者游标（只前进：登记表实现负责钳制），并同步到运行态。
func (f *Fanout) Ack(ctx context.Context, observerID string, cursors map[string]uint64) (contracthub.Observation, error) {
	updated, err := f.registry.Ack(ctx, observerID, cursors)
	if err != nil {
		return contracthub.Observation{}, err
	}
	f.mu.RLock()
	if stream, ok := f.observers[observerID]; ok {
		stream.mu.Lock()
		stream.observation.Cursors = updated.Clone().Cursors
		stream.mu.Unlock()
	}
	f.mu.RUnlock()
	return updated, nil
}

// Unregister 注销观察者（幂等）。等价于对应 Subscription.Close()。
func (f *Fanout) Unregister(ctx context.Context, observerID string) error {
	f.mu.Lock()
	stream := f.observers[observerID]
	delete(f.observers, observerID)
	f.mu.Unlock()
	if stream != nil {
		stream.mu.Lock()
		if !stream.closed {
			stream.closed = true
			stream.closing = true
			close(stream.done)
		}
		stream.backlog = nil
		stream.queue = nil
		stream.gap = nil
		stream.mu.Unlock()
	}
	err := f.registry.Unregister(ctx, observerID)
	if errors.Is(err, ErrObserverNotFound) {
		return nil
	}
	return err
}

// Get 读一条登记（副本）。
func (f *Fanout) Get(ctx context.Context, observerID string) (contracthub.Observation, error) {
	return f.registry.Get(ctx, observerID)
}

// List 按 ObserverID 升序列出全部登记。
func (f *Fanout) List(ctx context.Context) ([]contracthub.Observation, error) {
	return f.registry.List(ctx)
}

// ObserverCount 返回观察者表长度（判据：连接关闭后必须归零）。
func (f *Fanout) ObserverCount(ctx context.Context) int {
	observations, err := f.List(ctx)
	if err != nil {
		return -1
	}
	return len(observations)
}
