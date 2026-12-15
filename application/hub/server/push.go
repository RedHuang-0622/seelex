package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// push.go — 观察者推送的 RPC 面 + **逐连接推送循环**（wi-p1-push-rpc）。
//
// wi-p1-push 交付的是扇出器（`application/hub.Fanout`：保序 / 背压丢最新 / gap /
// replay / synced），但它只把帧放进观察者的有界队列，**没有人把队列搬上线**。
// 本文件补的就是这最后一公里，形状是「一条连接一个观察者一个循环」：
//
//	observer.register  → Fanout.Register（backlog: replay/synced）→ 回执出线 → 起循环
//	循环               → Subscription.Next（阻塞等待，不是轮询）→ FrameWriter.WriteFrame
//	observer.ack       → Fanout.Ack（只前进，由登记表钳制）
//	observer.unregister→ 关订阅 + 取消上下文（幂等）
//	连接断开 / 写失败  → 关订阅（不泄漏），写失败额外断开连接
//
// 三条纪律：
//  1. **不做业务、不等锁**：循环里只有"取一帧、写一帧"，没有定时器、没有扫描、
//     没有 store 调用。慢在谁身上就是谁的问题（背压由 Fanout 的有界队列承担）。
//  2. **回执先于第一帧推送**：循环在 register 的**回执写成功之后**才起（见
//     `startPendingPush`）。否则驱动会在拿到 observer_id 之前先看到 synced，
//     只能当成"未知来源的推送"丢掉。
//  3. **gap 也要送到**：`Subscription.Next` 会在 gap 屏障处交付 gap 帧，循环照原样
//     写出去——队列满/重播截断时驱动必须能看到"丢了 seq 几到几、下一步怎么办"，
//     而不是"什么也没发生"。

// LocalCodeObserverConflict 是观察者面的**本地**拒绝码（不在 13 个协议码内）：
// 「这条连接上已经有观察者」「你 ack 的不是你名下的观察者」「观察者已被注销」。
// 三种情况对驱动是同一句话：你手上的观察者句柄在这条连接上不再有效。
const LocalCodeObserverConflict = "OBSERVER_CONFLICT"

// observerRegisterParams 是 `observer.register` 的参数，逐字段对应
// `contracthub.Observation`（不另造一套形状：注册表里存的就是它）。
type observerRegisterParams struct {
	ObserverID string                        `json:"observer_id"`
	DriverID   string                        `json:"driver_id"`
	Kind       string                        `json:"kind"`
	Kinds      []string                      `json:"kinds,omitempty"`
	Filter     contracthub.ObservationFilter `json:"filter,omitempty"`
	QueueCap   int                           `json:"queue_cap,omitempty"`
	Cursors    map[string]uint64             `json:"cursors,omitempty"`
	FromCursor uint64                        `json:"from_cursor,omitempty"`
	// PID / BuildID 是**前端实例身份**（P0，只加两格，不加方法名）。
	//
	// 为什么板子要知道：`board.state.frontends[]` 必须能回答"现在几个窗口连着、
	// 各自跑的是哪一次构建"。混跑两代产物时，这一格是唯一的现场证据（谁该升）。
	// 缺省 = 老驱动没报，如实留空，不猜 pid 也不编 build_id。
	PID     int    `json:"pid,omitempty"`
	BuildID string `json:"build_id,omitempty"`
}

// observation 组装注册形状，并给 queue_cap 一个**有界**缺省值。
//
// `Observation.Validate` 要求 queue_cap > 0，缺省为 0 会被拒绝；这里补成
// `Fanout.DefaultQueueCap`（64）而不是放过——"没填"与"无界"必须能区分，
// 无界队列意味着一个不读的观察者能把板子的内存吃干净。
func (p observerRegisterParams) observation() contracthub.Observation {
	observation := contracthub.Observation{
		ObserverID: strings.TrimSpace(p.ObserverID),
		DriverID:   strings.TrimSpace(p.DriverID),
		Kind:       strings.TrimSpace(p.Kind),
		Kinds:      append([]string(nil), p.Kinds...),
		Filter:     p.Filter,
		QueueCap:   p.QueueCap,
		Cursors:    p.Cursors,
		FromCursor: p.FromCursor,
	}
	if observation.QueueCap <= 0 {
		observation.QueueCap = apphub.DefaultQueueCap
	}
	return observation
}

// observerRegisterResult 是注册回执：告诉驱动"接下来会有什么"。
//
// 刻意不承诺"第一帧一定是什么"：带 from_cursor 时可能先来 gap(replay_truncated)，
// 再来 replay，最后 synced；顺序由 Fanout 决定，驱动按方法名分类处理即可。
type observerRegisterResult struct {
	ObserverID  string `json:"observer_id"`
	Registered  bool   `json:"registered"`
	QueueCap    int    `json:"queue_cap"`
	FromCursor  uint64 `json:"from_cursor"`
	SessionHint int    `json:"filtered_sessions"`
}

// handleObserverRegister 登记观察者，并把这条连接交给推送循环。
func handleObserverRegister(ctx context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	push, refused := s.observerFanout()
	if refused != nil {
		return nil, refused
	}
	if conn == nil {
		return nil, protocolError(LocalCodeBadFrame, "observer.register 需要一条真实连接",
			"推送循环绑定在连接上：没有连接就没有收件人；请经管道发起注册")
	}
	var params observerRegisterParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "observer.register 参数无法解析: "+err.Error(),
			`参数形如 {"observer_id","driver_id","kind","kinds":["event"],`+
				`"filter":{"session_ids":["s-1"]},"queue_cap":64,"from_cursor":0}`)
	}
	for _, kind := range params.Kinds {
		if !apphub.IsPushKind(kind) {
			return nil, protocolError(LocalCodeBadFrame,
				fmt.Sprintf("kinds 里出现非推送种类 %q", kind),
				"合法取值："+strings.Join(apphub.PushKinds(), " / ")+"（留空表示全部）")
		}
	}
	// 一条连接一个观察者：两个观察者共用一条管道会让"回执/推送"两条流互相串味，
	// 而且注销、ack 的归属判断就没有唯一答案了。
	if existing, pending := conn.observerState(); existing != "" || pending {
		return nil, protocolError(LocalCodeObserverConflict,
			fmt.Sprintf("这条连接上已经有观察者 %q", existing),
			"一条连接一个观察者：先 "+contracthub.MethodObserverUnreg+"，或另开一条连接注册新的观察者")
	}
	observation := params.observation()
	subscription, err := push.Register(ctx, observation)
	if err != nil {
		return nil, observerRegisterError(err)
	}
	// 只挂起、不起循环：回执必须先出线（见 startPendingPush 的注释）。
	conn.setPendingSubscription(subscription)
	// 承载可观测（P0）：前端实例身份进登记表（pid/build_id 来自驱动自己报的两格）。
	// 与 liveness 无关——它只喂 board.state.frontends[]，删掉这条调用不影响任何判定。
	s.attachFrontend(observation, params.PID, params.BuildID, s.opts.Now().UTC())
	return &observerRegisterResult{
		ObserverID:  subscription.ObserverID(),
		Registered:  true,
		QueueCap:    observation.QueueCap,
		FromCursor:  observation.FromCursor,
		SessionHint: len(observation.Filter.SessionIDs),
	}, nil
}

// observerRegisterError 把注册失败翻成线上拒绝（校验类错误一律可行动）。
func observerRegisterError(err error) *contracthub.ProtocolError {
	switch {
	case errors.Is(err, contracthub.ErrMissingObserverID),
		errors.Is(err, contracthub.ErrMissingDriverID),
		errors.Is(err, contracthub.ErrMissingObserverKind),
		errors.Is(err, contracthub.ErrInvalidQueueCap):
		return protocolError(LocalCodeBadFrame, "observer.register 参数不合法: "+err.Error(),
			fmt.Sprintf("注册需要 {observer_id, driver_id, kind}；queue_cap 缺省 %d，必须为正",
				apphub.DefaultQueueCap))
	case errors.Is(err, apphub.ErrObserverExists):
		return protocolError(LocalCodeObserverConflict, "observer_id 已被占用: "+err.Error(),
			"观察者表不是可覆盖的游标表：先 "+contracthub.MethodObserverUnreg+
				"，或换一个 observer_id（同一驱动重连请用新 id + from_cursor）")
	}
	return protocolError(LocalCodeBadFrame, "observer.register 失败: "+err.Error(),
		"这是注册面的装配/参数问题；对照 error.message 修正后重试，不要盲目换 id")
}

// observerAckParams 是 `observer.ack` 的参数：每会话已确认的 seq（至少一个）。
type observerAckParams struct {
	ObserverID string            `json:"observer_id"`
	Cursors    map[string]uint64 `json:"cursors"`
}

// observerAckResult 回带**钳制之后**的游标：驱动据此发现"我刚才 ack 的 seq 倒退
// 了回去"（只前进），不必自己猜板子接受了哪个值。
type observerAckResult struct {
	ObserverID string            `json:"observer_id"`
	Cursors    map[string]uint64 `json:"cursors"`
	Acked      bool              `json:"acked"`
}

// handleObserverAck 推进游标（只前进，钳制在登记表实现里）。
func handleObserverAck(ctx context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	push, refused := s.observerFanout()
	if refused != nil {
		return nil, refused
	}
	var params observerAckParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "observer.ack 参数无法解析: "+err.Error(),
			`参数形如 {"observer_id":"obs-1","cursors":{"s-1":5}}`)
	}
	observerID := strings.TrimSpace(params.ObserverID)
	if observerID == "" {
		return nil, protocolError(LocalCodeBadFrame, "observer.ack 缺少 observer_id",
			"ack 必须指名是哪个观察者的游标：一条管道上可能有别的驱动的观察者")
	}
	if len(params.Cursors) == 0 {
		return nil, protocolError(LocalCodeBadFrame, "observer.ack 缺少 cursors",
			`游标形如 {"s-1":5}；没有游标的 ack 不会推进任何东西`)
	}
	if owned, _ := conn.observerState(); owned != observerID {
		return nil, protocolError(LocalCodeObserverConflict,
			fmt.Sprintf("观察者 %q 不属于这条连接（本连接：%q）", observerID, owned),
			"只准推进自己名下观察者的游标；先 observer.register 拿到 observer_id")
	}
	updated, err := push.Ack(ctx, observerID, params.Cursors)
	if err != nil {
		if errors.Is(err, apphub.ErrObserverNotFound) {
			return nil, protocolError(LocalCodeObserverConflict,
				fmt.Sprintf("观察者 %q 已不在登记表里（已注销，或已因 terminal gap 关闭）", observerID),
				"用 "+contracthub.MethodObserverRegister+" + from_cursor 重新注册：旧游标已随观察者一起消失")
		}
		return nil, protocolError(LocalCodeBadFrame, "observer.ack 失败: "+err.Error(),
			"这是登记表的装配/存储问题；看 hub 日志")
	}
	// 承载可观测（P0）：落的是**钳制之后**的游标（板子接受了哪个值，不是驱动报了哪个值）。
	s.ackFrontend(observerID, updated.Cursors)
	return &observerAckResult{ObserverID: observerID, Cursors: updated.Cursors, Acked: true}, nil
}

// observerUnregisterParams 是 `observer.unregister` 的参数。
type observerUnregisterParams struct {
	ObserverID string `json:"observer_id"`
}

// observerUnregisterResult 区分"这次真摘掉了"与"本来就没有"（幂等要有回执，
// 否则驱动无法区分"注销成功"与"发错地方被静默吞掉"）。
type observerUnregisterResult struct {
	ObserverID   string `json:"observer_id"`
	Unregistered bool   `json:"unregistered"`
	Already      bool   `json:"already"`
}

// handleObserverUnregister 幂等注销：先停循环（关订阅），再摘登记。
func handleObserverUnregister(ctx context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	push, refused := s.observerFanout()
	if refused != nil {
		return nil, refused
	}
	var params observerUnregisterParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "observer.unregister 参数无法解析: "+err.Error(),
			`参数形如 {"observer_id":"obs-1"}`)
	}
	observerID := strings.TrimSpace(params.ObserverID)
	if observerID == "" {
		return nil, protocolError(LocalCodeBadFrame, "observer.unregister 缺少 observer_id",
			"注销必须指名观察者；留空不会「注销全部」（那会把同一条管道上的推送关掉一半）")
	}
	owned, _ := conn.observerState()
	switch {
	case owned == "":
		// 这条连接已经没有任何观察者（从没注册 / 已被注销 / 流已因写失败关闭）。
		if _, err := push.Get(ctx, observerID); err == nil {
			// 活着，但不在你名下：别人（另一条连接）的观察者不能被你注销。
			return nil, protocolError(LocalCodeObserverConflict,
				fmt.Sprintf("观察者 %q 不在本连接名下", observerID),
				"注销只能由持有它的那条连接发起；不然一个驱动就能关掉另一个驱动的推送")
		}
		return &observerUnregisterResult{ObserverID: observerID, Unregistered: false, Already: true}, nil
	case owned != observerID:
		return nil, protocolError(LocalCodeObserverConflict,
			fmt.Sprintf("本连接的观察者是 %q，不是 %q", owned, observerID),
			"先注销你自己的观察者；一个连接不代管别人的观察者")
	}
	// 先停循环：关订阅会让阻塞在 Next 上的循环立刻返回 ErrObserverClosed，
	// 之后不会再有帧写进这条连接（避免"注销后又来一帧"的错序）。
	s.signalPushStop(conn)
	s.forgetFrontend(observerID)
	if err := push.Unregister(ctx, observerID); err != nil && !errors.Is(err, apphub.ErrObserverNotFound) {
		return nil, protocolError(LocalCodeBadFrame, "observer.unregister 失败: "+err.Error(),
			"这是登记表的装配/存储问题；看 hub 日志")
	}
	return &observerUnregisterResult{ObserverID: observerID, Unregistered: true}, nil
}

// observerFanout 取装配进来的推送面；没有装配时**显式拒绝**，绝不假装登记成功。
//
// 为什么可能没装配：`application/hub.Fanout` 持有的是"这块板的内存推送状态"，
// 由 boot 在起监听端时一起装配。没有它就没有队列、没有 seq、没有 gap——
// 回"已登记"等于让驱动永远等一个不会来的推送。
func (s *Server) observerFanout() (*apphub.Fanout, *contracthub.ProtocolError) {
	if s.opts.Push == nil {
		return nil, protocolError(LocalCodeMethodNotImplemented,
			"观察者推送未装配（Options.Push 为空）",
			"hub 启动时必须装配 application/hub.Fanout（boot.RunHub 已默认装配）；"+
				"不要重试，这是装配缺陷")
	}
	return s.opts.Push, nil
}

// startPendingPush 在 register 的**回执写成功之后**把挂起的订阅交给推送循环。
//
// 为什么不在处理器里直接起循环：推送与回执共用一条管道，先起循环就可能让
// `synced` 抢在 register 回执之前到达——驱动还没拿到 observer_id，只能把它当
// 未知来源的推送丢掉，然后永远等一次不会重发的 synced。
func (s *Server) startPendingPush(state *connState) {
	if state == nil {
		return
	}
	state.pushMu.Lock()
	subscription := state.pendingSubscription
	state.pendingSubscription = nil
	if subscription == nil {
		state.pushMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	state.pushSubscription = subscription
	state.pushObserverID = subscription.ObserverID()
	state.pushCancel = cancel
	state.pushDone = done
	state.pushMu.Unlock()

	// 与 Shutdown 的竞争：closed 的先置位与 WaitGroup.Add 在同一把锁下，
	// 所以不会出现"Wait 已经开始，Add 才到"（那会 panic 或漏等一条协程）。
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		cancel()
		_ = subscription.Close()
		if state.clearPush(subscription) {
			s.forgetFrontend(subscription.ObserverID())
		}
		return
	}
	s.pushWG.Add(1)
	s.mu.Unlock()

	s.loopsMu.Lock()
	if s.loops == nil {
		s.loops = make(map[*connState]struct{})
	}
	s.loops[state] = struct{}{}
	s.loopsMu.Unlock()

	go s.runPushLoop(ctx, state, subscription, done)
}

// runPushLoop 是逐连接推送循环：**取一帧、写一帧**，直到流结束或写失败。
//
// 没有任何定时器与扫描：`Next` 阻塞等待"有货"信号（Publish 在同一临界区里
// 分配 seq、入队、唤醒）。慢观察者的背压由 Fanout 的有界队列承担——队满时
// Fanout 会交付 gap 帧，而不是让这里堆积。
func (s *Server) runPushLoop(ctx context.Context, state *connState, subscription *apphub.Subscription, done chan struct{}) {
	defer s.pushWG.Done()
	defer close(done)
	defer s.forgetLoop(state)
	observerID := subscription.ObserverID()
	// 连接消失 / 流结束 = 这个前端实例不在了：登记行随之消失（P0）。
	// 只在"我仍是当前订阅"时清理：旧订阅延迟退场不能抹掉同连接的新观察者
	// （同一 observer_id 复用；clearPush 用订阅身份判断归属）。
	// 与 liveness 无关：前端本来就可以随时死，死的表现就是"这一行不在了"。
	defer func() {
		if state.clearPush(subscription) {
			s.forgetFrontend(observerID)
		}
	}()
	for {
		pushFrame, err := subscription.Next(ctx)
		if err != nil {
			// 三种结束都不是异常：主动注销 / terminal gap 之后流已关闭 / 连接在收尾。
			if !errors.Is(err, apphub.ErrObserverClosed) && !errors.Is(err, context.Canceled) {
				s.logf("push: observer=%s 流结束: %v", observerID, err)
			}
			return
		}
		// 推送帧的 id 留空：它是"板 → 驱动"的通知，不是命令，驱动不得回执。
		// 相关性靠 (session_id, seq) 表达，靠 id 反而会造出"每条推送都对一次账"。
		wire, err := pushFrame.ContractFrame("")
		if err != nil {
			s.logf("push: observer=%s 帧编码失败 method=%s: %v", observerID, pushFrame.Method, err)
			_ = subscription.Close()
			return
		}
		writeStarted := time.Now()
		if err := state.writer.WriteFrame(wire); err != nil {
			// 写**超时**与写**失败**要分开记（wi-p3-backpressure）：超时是"对端不读"
			// 的实证（这一帧没送达，需要从 from_cursor 补），断线是"连接没了"。
			// 分类只走 classifyWriteFailure 一处（write_failure.go），日志里带
			// class / method / 字节数；超时另外落 PushWriteFailure 记录。
			failure := s.logWriteFailure("push", pushFrame.Method, wire, err)
			if failure.Class == writeFailureTimeout {
				s.notePushWriteTimeout(observerID, pushFrame, time.Since(writeStarted), err)
			}
			_ = subscription.Close()
			s.closeConn(state)
			return
		}
	}
}

// signalPushStop 停一条连接的推送循环：先关订阅（阻塞中的 Next 立刻返回），
// 再取消上下文。**不等循环退出**——写帧可能卡在对端的管道缓冲上，等待会把
// 调用方（连接读循环 / Shutdown）一起拖住；退出由 pushWG 在 Shutdown 里统一等。
func (s *Server) signalPushStop(state *connState) {
	if state == nil {
		return
	}
	state.pushMu.Lock()
	subscription, cancel := state.pushSubscription, state.pushCancel
	pending := state.pendingSubscription
	state.pushSubscription, state.pushCancel, state.pushDone = nil, nil, nil
	state.pushObserverID = ""
	state.pendingSubscription = nil
	state.pushMu.Unlock()
	if pending != nil {
		// 回执没写成功就断开：挂起的订阅也必须摘掉，否则观察者表里留一条幽灵。
		_ = pending.Close()
	}
	if subscription != nil {
		_ = subscription.Close()
	}
	if cancel != nil {
		cancel()
	}
}

// stopAllPushes 是 Shutdown 的第一步：把所有在跑的推送循环**都停掉**（只发信号）。
//
// 顺序上的承诺是「先停推送、再关监听端」：监听端一关，就不再接新连接，
// 但已经在写的推送不应该在新连接进来之前抢先出线（那会让驱动的最后一帧
// 落在"板子已经声明自己关了"之后）。
func (s *Server) stopAllPushes() {
	s.loopsMu.Lock()
	states := make([]*connState, 0, len(s.loops))
	for state := range s.loops {
		states = append(states, state)
	}
	s.loopsMu.Unlock()
	for _, state := range states {
		s.signalPushStop(state)
	}
}

// forgetLoop 在推送循环自退场时摘掉登记（否则 Shutdown 会对一堆死循环发信号）。
func (s *Server) forgetLoop(state *connState) {
	s.loopsMu.Lock()
	delete(s.loops, state)
	s.loopsMu.Unlock()
}

// closeConn 关掉一条连接的底层句柄（推送写失败时的断开路径）。
func (s *Server) closeConn(state *connState) {
	if state == nil || state.conn == nil {
		return
	}
	if err := state.conn.Close(); err != nil {
		s.logf("push: 关连接失败: %v", err)
	}
}
