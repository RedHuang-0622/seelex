package session

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// TestToolEventStateMultiObserver 验证工具事件多观察者：
// SetCallback（main 路径）+ Subscribe（实时流路径）并行收到，取消后不再收到。
func TestToolEventStateMultiObserver(t *testing.T) {
	state := NewToolEventState()
	var callbackSeen []string
	var observerSeen []string
	state.SetCallback(func(event SubagentToolEvent) {
		callbackSeen = append(callbackSeen, event.ID)
	})
	cancel := state.Subscribe(func(event SubagentToolEvent) {
		observerSeen = append(observerSeen, event.ID)
	})

	state.Publish(SubagentToolEvent{ID: "t1", Status: dto.ToolEventRunning})
	cancel()
	state.Publish(SubagentToolEvent{ID: "t2", Status: dto.ToolEventSuccess})

	if len(callbackSeen) != 2 {
		t.Fatalf("callback seen = %v, want 2 events", callbackSeen)
	}
	if len(observerSeen) != 1 || observerSeen[0] != "t1" {
		t.Fatalf("observer seen = %v, want [t1] (canceled after t1)", observerSeen)
	}
}

// 注意：历史上的 TestMiddlewareStampsToolKindFromPort 已随 SubagentToolEvent.Kind
// 退役删除（2026-11-11）——工具事件不再承载分类读数，分类判据唯一在权限
// 路由组表，前端按 Name 查 runtime 快照目录。
