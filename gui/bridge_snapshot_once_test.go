package gui

// bridge_snapshot_once_test.go — "一次会话切换只读一遍快照"的回归钉子。
//
// 背景（性能排查结论）：BeginNewSession / ResumeSession 的同步路径上，
// viewSnapshot()（= deps.ViewSnapshot.Snapshot，生产实现是 session.attach +
// account.list + session.list + workspace.read 四条串行 RPC）曾被完整执行 3 遍：
//
//  1. syncSubscriptionToView 先读一遍比较会话键（bridge.go）；
//  2. resubscribe → subscribeViewLocked 再读一遍取订阅键；
//  3. 新 relay 的首帧 seelex:ready 又读一遍作为基线。
//
// 用户拍板：同一份快照只读一遍——比较用的快照必须传给 resubscribe /
// subscribeViewLocked 复用，relay 首帧 ready 复用同一份作为基线（seelex:ready
// 帧语义与字段逐字不变，G2/B3c 订阅对齐不变量）。本测试在 fake 的 ViewSnapshot
// 读面上计数，断言一次切换期间底层读面调用次数 == 1。

import (
	"context"
	"testing"
)

func TestBridgeViewSwitchReadsSnapshotOnce(t *testing.T) {
	cases := []struct {
		name     string
		switchFn func(bridge *Bridge) error
	}{
		{"BeginNewSession", func(bridge *Bridge) error { return bridge.BeginNewSession() }},
		{"ResumeSession", func(bridge *Bridge) error { return bridge.ResumeSession("session-next") }},
	}
	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			app := &sessionAwareFakeApplication{fakeApplication: newFakeApplication()}
			bridge, err := NewBridge(app.deps(), Options{})
			if err != nil {
				t.Fatalf("NewBridge: %v", err)
			}
			emitted := make(chan emittedEvent, 16)
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(func() {
				cancel()
				bridge.Stop()
			})
			bridge.Start(ctx, func(_ context.Context, name string, payload any) {
				emitted <- emittedEvent{name: name, payload: payload}
			})
			// 初始 ready 投递完成后才开始计数：Start 自己的那一遍快照读取
			// 不属于"一次会话切换"的范围。
			if ready := waitEmitted(t, emitted); ready.name != "seelex:ready" {
				t.Fatalf("first event = %q, want seelex:ready", ready.name)
			}
			app.snapshotMu.Lock()
			callsBefore := app.snapshotCalls
			app.snapshotMu.Unlock()

			if err := testCase.switchFn(bridge); err != nil {
				t.Fatalf("%s: %v", testCase.name, err)
			}
			// 等换代 relay 的 ready 基线投递完成再对账：ready 是该次切换路径上
			// 最后一次快照读取（复用后），投递完读次数即定格。
			if ready := waitEmitted(t, emitted); ready.name != "seelex:ready" {
				t.Fatalf("event after %s = %q, want seelex:ready (rebuilt subscription baseline)", testCase.name, ready.name)
			}
			app.snapshotMu.Lock()
			calls := app.snapshotCalls - callsBefore
			invalidations := app.invalidateCalls
			app.snapshotMu.Unlock()
			if calls != 1 {
				t.Fatalf("%s 期间视图快照读面被调用 %d 次，want 1（同一份快照只读一遍：比较、订阅键、ready 基线必须复用）", testCase.name, calls)
			}
			if invalidations == 0 {
				t.Fatalf("%s 切换后没有作废附加读面缓存：旧 observer filter 下投影的目录（empty-draft attached 优先 + 1s TTL）会在新会话首帧复用，导致新建空草稿重复行/缺失", testCase.name)
			}
		})
	}
}
