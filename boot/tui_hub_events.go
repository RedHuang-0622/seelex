package boot

// tui_hub_events.go 是 TUI 的**事件端口**（`observer.register` 那一格）：
// 推送帧 → `event.Subscription`。
//
// 三条纪律：
//  1. **只做叫醒**：每条推送只翻成一个事件交给 TUI，TUI 收到事件就重取快照；
//     帧载荷不拼成本地增量（板上快照才是事实）。
//  2. **一次注册**：一条驱动连接只注册一个观察者（`hubclient` 侧也只允许一次），
//     `Subscribe` 与 `SubscribeSession` 共用同一份通道。
//  3. **慢消费者丢事件不丢帧**：队列满时丢这条事件并记日志——读循环一堵，板子
//     那边的连接会因为写超时被判"对端不读"而摘订阅（P3 的背压判据）。

import (
	"context"
	"encoding/json"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/kernel/event"
)

// Subscribe 订阅推送（跟随全部会话）。
func (h *TUIHub) Subscribe(buffer int) event.Subscription {
	subscription, err := h.SubscribeSession("", buffer)
	if err != nil {
		h.logf("✗ observer.register 失败: %v", err)
		return event.Subscription{Events: make(chan event.Event)}
	}
	return subscription
}

// SubscribeSession 注册观察者（`observer.register`）并交回事件通道。
//
// sessionID 在这里**不过滤**：TUI 传空串的语义是"跟随当前视图会话"，而驱动侧
// 没有进程内视图，跟着板上全部会话收帧、由每帧自带的 session_id 归属才对。
func (h *TUIHub) SubscribeSession(_ string, buffer int) (event.Subscription, error) {
	h.subMu.Lock()
	defer h.subMu.Unlock()
	if h.subscription.Events != nil {
		return h.subscription, nil
	}
	if buffer < 1 {
		buffer = 1
	}
	h.logf("→ observer.register observer=%s kind=tui", h.opts.DriverID)
	pushes, err := h.ports.Observations.Observe(context.Background(), port.ObservationOptions{
		ObserverID: h.opts.DriverID, DriverID: h.opts.DriverID, Kind: "tui",
	})
	if err != nil {
		return event.Subscription{}, err
	}
	h.logf("← observer.register 已订阅（synced 帧随后到达）")
	events := make(chan event.Event, buffer)
	h.subscription = event.Subscription{Events: events}
	go h.pump(pushes, events)
	return h.subscription, nil
}

// pump 把推送帧翻成事件。
//
// 通道**不关闭**：TUI 的等待循环在通道关闭后会立刻再读一次（读到零值事件 →
// 重取快照 → 再读），关通道等于把它变成忙等。连接断了驱动就停在最后一帧，
// 自动重连与"断线提示"是 P6 的事。
func (h *TUIHub) pump(pushes <-chan port.Push, out chan<- event.Event) {
	for push := range pushes {
		h.logf("← %s session=%s seq=%d", push.Method, push.SessionID, push.Seq)
		if push.Method == port.PushLocalGap || push.Method == port.PushGap {
			h.logf("  推送缺口：按快照重取补齐（不做本地增量续传）")
		}
		h.trackTurn(push)
		select {
		case out <- h.eventOf(push):
		default:
			// 慢消费者：丢这条事件（快照仍是事实源）。丢一条远好过堵住读循环。
			h.logf("  事件通道满，丢弃一条 %s（快照仍可重取）", push.Method)
		}
	}
	h.logf("推送流结束（连接已断）：驱动停在最后一帧")
}

func (h *TUIHub) eventOf(push port.Push) event.Event {
	envelope := event.Event{Seq: push.Seq, SessionID: push.SessionID}
	if view, ok := push.HostEvent(); ok {
		envelope.Kind = event.EventKind(view.Kind)
		envelope.Payload = view.Payload
		return envelope
	}
	envelope.Kind = event.EventKind("hub." + push.Method)
	envelope.Payload = push.Params
	return envelope
}

// trackTurn 把 `turn.*` 事件折成回合运行态（D16：起止以事件为准，回执只表示受理）。
//
// 为什么非记不可：TUI 的 `ctrl+c` 只在 `Chat.Running` 为真时走 `Lifecycle`
// （`tui.Model.handleKey` 的运行态分支），而驱动形态的 `session.snapshot` 只回
// 会话**进程级**状态（dormant/active/idle），没有回合级 running（板上也不该猜）。
// 不记这两个字段，`turn.off` 端口在界面上就永不可达——接了等于没接。
//
// 只认本会话的帧：别的会话的回合不该改当前视图的运行态（`push.SessionID` 由板的
// 扇出器打上，空串表示板没给归属，按当前会话算）。
func (h *TUIHub) trackTurn(push port.Push) {
	view, ok := push.HostEvent()
	if !ok {
		return
	}
	h.mu.Lock()
	current := h.sessionID
	h.mu.Unlock()
	if current != "" && push.SessionID != "" && push.SessionID != current {
		return
	}
	switch {
	case view.Kind == contracthub.HostEventTurnStarted:
		var payload contracthub.TurnStartedPayload
		if len(view.Payload) > 0 {
			_ = json.Unmarshal(view.Payload, &payload)
		}
		h.mu.Lock()
		h.running, h.turnID = true, payload.TurnID
		h.mu.Unlock()
		h.logf("  回合运行态 ← %s turn_id=%q（ctrl+c 因此可中止）", view.Kind, payload.TurnID)
	case contracthub.IsTerminalTurnEvent(view.Kind):
		h.mu.Lock()
		h.running, h.turnID = false, ""
		h.mu.Unlock()
		h.logf("  回合运行态 ← %s（回合已结束）", view.Kind)
	}
}
