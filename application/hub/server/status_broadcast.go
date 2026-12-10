package server

// status_broadcast.go —— 状态事实广播的**合并窗口**（F4）。
//
// 为什么需要它：后台会话的每次 running → idle（或失败分类变化）都会让账本变一次。
// 一次回合收尾往往伴随若干次 chat 状态发布（排队/运行/终态），逐条广播会把前端
// 的整份刷新打成风暴。这里按会话合并：窗口内的多次变化只推一条
// `board.event{kind:"sessions.changed"}`，载荷只带"哪些会话变了"，前端重读权威
// `session.list`——广播不是第二份事实通道。
//
// 生命周期：懒启动定时器（无变化 = 无定时器），`stop` 在 Server.Close 里调用；
// 停止后到达的 schedule 直接丢弃（板已经在收尾，不再产生新的显示面唤醒）。

import (
	"sync"
	"time"
)

// DefaultStatusBroadcastInterval 是合并窗口的出厂值。
//
// 取值理由：一次后台回合收尾的显示延迟加 100ms 人眼不可辨（侧栏本来就不是逐帧面），
// 而它把同一收尾段内的多次账本变化压成一条广播。
const DefaultStatusBroadcastInterval = 100 * time.Millisecond

// statusBroadcast 是状态事实广播的合并器。零值不可用，用 newStatusBroadcast 装配。
type statusBroadcast struct {
	mu       sync.Mutex
	pending  map[string]struct{}
	timer    *time.Timer
	interval time.Duration
	stopped  bool
}

// newStatusBroadcast 装配合并器：interval == 0 取出厂值；<0 = 不合并（逐条立即广播）。
func newStatusBroadcast(interval time.Duration) *statusBroadcast {
	if interval == 0 {
		interval = DefaultStatusBroadcastInterval
	}
	return &statusBroadcast{pending: make(map[string]struct{}), interval: interval}
}

// schedule 登记一个"该会话的状态事实变了"。publish 由调用方给出（通常是
// Server.publishStatusChanged），只在真正要发一条广播时调用。
func (b *statusBroadcast) schedule(sessionID string, publish func(sessionIDs []string)) {
	if b == nil {
		return
	}
	b.mu.Lock()
	if b.stopped {
		b.mu.Unlock()
		return
	}
	if sessionID != "" {
		b.pending[sessionID] = struct{}{}
	}
	if b.interval < 0 {
		ids := b.takeLocked()
		b.mu.Unlock()
		publishStatusIDs(publish, ids)
		return
	}
	if b.timer == nil {
		b.timer = time.AfterFunc(b.interval, func() { b.fire(publish) })
	}
	b.mu.Unlock()
}

// fire 是定时器到期：取走当前 pending 并发一条广播。
func (b *statusBroadcast) fire(publish func([]string)) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.timer = nil
	if b.stopped {
		b.mu.Unlock()
		return
	}
	ids := b.takeLocked()
	b.mu.Unlock()
	publishStatusIDs(publish, ids)
}

// takeLocked 取走 pending（调用方持有 b.mu）。
func (b *statusBroadcast) takeLocked() []string {
	if len(b.pending) == 0 {
		return nil
	}
	ids := make([]string, 0, len(b.pending))
	for id := range b.pending {
		ids = append(ids, id)
	}
	clear(b.pending)
	return ids
}

// stop 停掉定时器并丢弃未发出的合并项（板关闭路径）。
func (b *statusBroadcast) stop() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.stopped = true
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
	b.pending = nil
	b.mu.Unlock()
}

func publishStatusIDs(publish func([]string), ids []string) {
	if len(ids) == 0 || publish == nil {
		return
	}
	publish(ids)
}
