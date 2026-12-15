package server

// observer_lifecycle_test.go —— 复现 case6 的板侧竞态：同一连接复用观察者 ID
// 切换订阅时，旧推送循环延迟退出会把**新观察者**的运行态清掉
// （connState.clearPush 无条件清 pushObserverID），随后 observer.unregister 被
// 判成 OBSERVER_CONFLICT「不在本连接名下」。

import (
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
)

func TestStalePushLoopCleanupDoesNotClearNewObserver(t *testing.T) {
	oldSub := &apphub.Subscription{}
	newSub := &apphub.Subscription{}
	state := &connState{pushSubscription: newSub, pushObserverID: "seelex-gui"}

	// 旧推送循环退出时的清理动作：它只拥有 oldSub，不得清掉 newSub 的状态。
	if state.clearPush(oldSub) {
		t.Fatal("旧订阅不应被认定为当前推送订阅")
	}

	if owned, pending := state.observerState(); owned != "seelex-gui" || pending {
		t.Fatalf("旧推送循环清理误删了新观察者运行态: owned=%q pending=%v", owned, pending)
	}
	if !state.clearPush(newSub) {
		t.Fatal("当前订阅退出时必须清理自己的运行态")
	}
	if owned, pending := state.observerState(); owned != "" || pending {
		t.Fatalf("当前订阅清理后状态未归零: owned=%q pending=%v", owned, pending)
	}
}
