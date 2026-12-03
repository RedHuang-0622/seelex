package gui

import (
	"errors"
	"testing"
)

// 2026-12-03：composer 的停止键必须是“急停”——先写 goal 暂停位（否则下一轮边界
// 自动续跑，用户看到“停了又跑”），再走 turn.off。
func TestBridgeCancelChatAlsoPausesGoalContinuation(t *testing.T) {
	fake := newFakeApplication()
	bridge, err := NewBridge(fake.deps(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancelErr := bridge.CancelChat("")
	if cancelErr != nil {
		t.Fatalf("CancelChat: %v", cancelErr)
	}
	if !cancelled {
		t.Fatal("CancelChat 应返回已停止")
	}
	if !fake.goalPaused {
		t.Fatal("停止回合必须同时写 goal 暂停位（否则自动续跑会在下一轮重新起跑）")
	}
}

// 没有 active goal / 续跑被关时 GoalPause 会报错：那不是停止失败，回合仍必须被取消。
func TestBridgeCancelChatSurvivesGoalPauseFailure(t *testing.T) {
	fake := newFakeApplication()
	fake.goalErr = errors.New("没有 active goal")
	bridge, err := NewBridge(fake.deps(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancelErr := bridge.CancelChat("")
	if cancelErr != nil {
		t.Fatalf("goal 暂停失败不应阻断停止: %v", cancelErr)
	}
	if !cancelled {
		t.Fatalf("回合必须仍被取消: cancelled=%v", cancelled)
	}
}
