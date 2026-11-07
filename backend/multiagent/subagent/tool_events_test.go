package session

import (
	"context"
	"testing"

	"github.com/RedHuang-0622/Seele/tools"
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

// TestMiddlewareStampsToolKindFromPort 钉住「子代理工具事件的 kind 来自注入的判据
// 端口」：判据唯一落在 backend/tool/registry.KindOf（由引擎装配处注入，本包不复制
// 前缀判断），中间件发布的 started/completed 两帧都要带上判据读数；未注入时回退
// 空串（旧事件无 kind 的兼容态）。
func TestMiddlewareStampsToolKindFromPort(t *testing.T) {
	state := NewToolEventState()
	var got []SubagentToolEvent
	state.SetCallback(func(event SubagentToolEvent) { got = append(got, event) })
	state.SetToolKindOf(func(toolName string) string {
		if toolName == "read_file" {
			return "read"
		}
		return ""
	})

	next := tools.HandlerFunc(func(context.Context, string) (string, error) { return "ok", nil })
	handler := state.Middleware()("read_file", next)
	// 工具事件只在场景作用域内投影（真场景 ctx 或 WithSceneToolEvents 标记）。
	ctx := WithSceneToolEvents(context.Background(), "node-a")
	if _, err := handler.Execute(ctx, "{}"); err != nil {
		t.Fatalf("next handler 执行不该报错：%v", err)
	}

	if len(got) != 2 {
		t.Fatalf("一次工具调用应发 started + completed 两帧，得到 %d 帧", len(got))
	}
	for _, frame := range got {
		if frame.Kind != "read" {
			t.Fatalf("工具事件必须带注入判据给出的 kind=%q，得到 %q：%+v", "read", frame.Kind, frame)
		}
	}

	// 未装配判据端口 ⇒ Kind 空串（wire 兼容回退）。
	bare := NewToolEventState()
	var bareFrames []SubagentToolEvent
	bare.SetCallback(func(event SubagentToolEvent) { bareFrames = append(bareFrames, event) })
	bareHandler := bare.Middleware()("read_file", next)
	if _, err := bareHandler.Execute(WithSceneToolEvents(context.Background(), "node-a"), "{}"); err != nil {
		t.Fatalf("next handler 执行不该报错：%v", err)
	}
	for _, frame := range bareFrames {
		if frame.Kind != "" {
			t.Fatalf("未注入判据端口时 Kind 应回退空串，得到 %q", frame.Kind)
		}
	}
}
