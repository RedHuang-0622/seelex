package conversation_test

import (
	"sync"
	"testing"

	applicationconversation "github.com/RedHuang-0622/seelex/application/conversation"
	sessioncase "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/middle/protocol/model"
)

// TestStopPausesMainSessionToo 钉住"暂停位对所有会话同等生效"（2026-12-03 用户裁决）：
// 主会话（无子会话、无待发队列）按下停止后同样是 paused——
//   - queueHeld 置位（回合收尾不提升 pending，即使当下队列是空的）；
//   - paused 置位（释放面据此把它当"忙"，不被 LRU 卸载/回收，保留上下文与进程）；
//   - 本轮 ctx 被取消。
//
// 这条判据**不得**收窄成"只 pin 派生/子代理会话"：那会让主会话停止后被 LRU 淘汰。
func TestStopPausesMainSessionToo(t *testing.T) {
	unit, err := sessioncase.NewSessionUnit("session-main")
	if err != nil {
		t.Fatal(err)
	}
	unit.SetChatState(model.ChatState{Running: true, RequestID: "turn-1"}, nil)
	cancelled := 0
	unit.SetCancel(func() { cancelled++ })

	stop := applicationconversation.NewStop(applicationconversation.StopDeps{
		ViewMu:      &sync.RWMutex{},
		SessionUnit: func(string) *sessioncase.SessionUnit { return unit },
		Queue:       applicationconversation.NewQueue(applicationconversation.QueueDeps{}),
	})

	result, _ := stop.Stop("session-main", "", false)

	if !result.Acted() || !result.Cancelled {
		t.Fatalf("主会话停止未动任何东西: %+v", result)
	}
	if cancelled != 1 {
		t.Fatalf("本轮 ctx 取消次数 = %d, want 1", cancelled)
	}
	if !unit.QueueHeld() {
		t.Fatal("主会话停止后应置队列 hold（回合收尾不得提升待发输入）")
	}
	if !unit.Paused() {
		t.Fatal("主会话停止后必须置 paused（暂停位对主会话同样生效）")
	}
}
