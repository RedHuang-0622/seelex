package tui

// tui_hub_events.go 是 TUI 的**事件端口**（`observer.register` 那一格）：
// 推送帧 → `protocol.Event` 事件通道。
//
// 三条纪律：
//  1. **事件先落地**：推送翻成统一事件交给 TUI；文本、工具、运行态与交互由
//     `applyLiveEvent` 直接折叠，只有明确缺口/恢复边界才重取快照。
//  2. **一次注册**：一条驱动连接只注册一个观察者（`hubclient` 侧也只允许一次），
//     `Subscribe` 与 `SubscribeSession` 共用同一份通道。
//  3. **慢消费者丢事件不丢帧**：队列满时丢这条事件并记日志——读循环一堵，板子
//     那边的连接会因为写超时被判"对端不读"而摘订阅（P3 的背压判据）。
//
// 事件信封取 `contract/protocol.Event`（wire 威权；M4 起 TUI 不再经 `kernel/event`
// 的活对象 Subscription，取消/关闭语义见 `dependencies.go` 的 EventReader 注释）。

import (
	"context"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/boardview"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// Subscribe 订阅推送（跟随全部会话）。
func (h *DriverClient) Subscribe(buffer int) <-chan protocol.Event {
	events, err := h.SubscribeSession("", buffer)
	if err != nil {
		h.logf("✗ observer.register 失败: %v", err)
		// 与旧形状逐字等价：给一条**永不投递也不关闭**的通道，等待方停在那里
		// （关通道会让等待循环立即再读一次，变成忙等——见 pump 注释）。
		return make(chan protocol.Event)
	}
	return events
}

// SubscribeSession 注册观察者（`observer.register`）并交回事件通道。
//
// sessionID 在这里**不过滤**：TUI 传空串的语义是"跟随当前视图会话"，而驱动侧
// 没有进程内视图，跟着板上全部会话收帧、由每帧自带的 session_id 归属才对。
//
// **一次注册**：非 nil 的 h.events = 观察者已在板侧注册，直接交回同一份通道
// （hubclient 每连接只允许一个观察者，第二次 Observe 会被拒绝）。
func (h *DriverClient) SubscribeSession(_ string, buffer int) (<-chan protocol.Event, error) {
	h.subMu.Lock()
	defer h.subMu.Unlock()
	if h.events != nil {
		return h.events, nil
	}
	if buffer < 1 {
		buffer = 1
	}
	h.logf("→ observer.register observer=%s kind=tui", h.opts.DriverID)
	pushes, err := h.ports.Observations.Observe(context.Background(), port.ObservationOptions{
		ObserverID: h.opts.DriverID, DriverID: h.opts.DriverID, Kind: "tui",
	})
	if err != nil {
		return nil, err
	}
	h.logf("← observer.register 已订阅（synced 帧随后到达）")
	events := make(chan protocol.Event, buffer)
	h.events = events
	go h.pump(pushes, events)
	return h.events, nil
}

// AckEvents advances the board observer cursor after the TUI has applied the
// event. The cursor is delivery_seq, not the durable journal seq.
func (h *DriverClient) AckEvents(sessionID string, deliverySeq uint64) {
	if h == nil || h.ports.Observations == nil || sessionID == "" || deliverySeq == 0 {
		return
	}
	if err := h.ports.Observations.Ack(context.Background(), map[string]uint64{sessionID: deliverySeq}); err != nil {
		h.logf("✗ observer.ack session=%s seq=%d: %v", sessionID, deliverySeq, err)
	}
}

// pump 把推送帧翻成事件。
//
// 通道**不关闭**（取消/关闭语义：谁都不关这条通道——TUI 的等待循环在通道关闭后
// 会立刻再读一次（读到零值事件 → 重取快照 → 再读），关通道等于把它变成忙等。
// 连接断了驱动就停在最后一帧，自动重连与"断线提示"是 P6 的事；进程退出随进程
// 回收，没有单独的退订路径）。
func (h *DriverClient) pump(pushes <-chan port.Push, out chan<- protocol.Event) {
	for push := range pushes {
		h.logf("← %s session=%s seq=%d", push.Method, push.SessionID, push.Seq)
		if boardview.IsGapPush(push) {
			h.logf("  推送缺口：按快照重取补齐（不做本地增量续传）")
			h.emit(out, push, protocol.Event{
				Seq:       push.Seq,
				SessionID: push.SessionID,
				Kind:      protocol.EventResyncRequired,
			})
			continue
		}
		projected, ok := h.eventOf(push)
		if !ok {
			continue
		}
		h.trackTurn(push)
		h.emit(out, push, projected)
	}
	h.logf("推送流结束（连接已断）：驱动停在最后一帧")
}

func (h *DriverClient) emit(out chan<- protocol.Event, push port.Push, envelope protocol.Event) {
	select {
	case out <- envelope:
	default:
		// 慢消费者：丢这条事件并由上层重同步；快照只用于补齐这次明确缺口。
		h.logf("  事件通道满，丢弃一条 %s（将按缺口重同步）", push.Method)
	}
}

func (h *DriverClient) eventOf(push port.Push) (protocol.Event, bool) {
	projected, ok := boardview.EventOfPush(push)
	if !ok {
		return protocol.Event{}, false
	}
	return protocol.Event{
		Seq:         projected.Seq,
		DeliverySeq: projected.DeliverySeq,
		Revision:    projected.Revision,
		RequestID:   projected.RequestID,
		SessionID:   projected.SessionID,
		Kind:        protocol.EventKind(projected.Kind),
		Payload:     projected.Payload,
	}, true
}

// trackTurn 把 `turn.*` 事件折成回合运行态（D16：起止以事件为准，回执只表示受理）。
//
// 规则在 `driver/boardview` 的 `TrackTurn`（B11，与"啥算回合事实、跨会话的帧算不算"
// 这些判断一起）；这里只负责把"发生了什么"翻成驱动器自己的两行帧日志——日志文案
// 是前端的事，规则不是。
//
// 为什么非记不可：TUI 的 `ctrl+c` 只在 `Chat.Running` 为真时走 `Lifecycle`
// （`tui.Model.handleKey` 的运行态分支），而驱动形态的 `session.snapshot` 只回
// 会话**进程级**状态（dormant/active/idle），没有回合级 running（板上也不该猜）。
// 不记这两个字段，`turn.off` 端口在界面上就永不可达——接了等于没接。
func (h *DriverClient) trackTurn(push port.Push) {
	h.mu.Lock()
	change, kind, turnID := h.view.TrackTurn(push)
	h.mu.Unlock()
	switch change {
	case boardview.TurnStarted:
		h.logf("  回合运行态 ← %s turn_id=%q（ctrl+c 因此可中止）", kind, turnID)
	case boardview.TurnEnded:
		h.logf("  回合运行态 ← %s（回合已结束）", kind)
	}
}
