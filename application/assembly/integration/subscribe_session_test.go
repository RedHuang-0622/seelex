package integration

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	assembly "github.com/RedHuang-0622/seelex/application/assembly"
	protocol_event "github.com/RedHuang-0622/seelex/middle/protocol/event"
)

// TestSubscribeSessionFollowsDraftMaterialization 验证早分配 SID 后，草稿
// 订阅直接使用草稿真实 ID：首轮提交物化复用同一 ID，订阅全程收到本会话
// 事件（G4 先行：草稿持有真实 sessionID，不再需要"空 sid 跟随视图"）。
func TestSubscribeSessionFollowsDraftMaterialization(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{lazyStart: true})
	draftID := viewSnapshot(t, service.components.frontendSnapshot).Session.ID
	if draftID == "" || !viewSnapshot(t, service.components.frontendSnapshot).Session.Draft {
		t.Fatal("expected the service to start as an unmaterialized draft with pre-assigned ID")
	}
	subscription, err := service.components.view.SubscribeSession(draftID, 256)
	if err != nil {
		t.Fatalf("SubscribeSession(draft id): %v", err)
	}
	defer subscription.Close()

	if err := service.components.submission.Submit(context.Background(), "first question"); err != nil {
		t.Fatal(err)
	}
	if err := service.components.lifecycleApplication.WaitForIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	materialized := viewSnapshot(t, service.components.frontendSnapshot).Session.ID
	if materialized != draftID {
		t.Fatalf("materialized ID = %q, want pre-assigned draft ID %q", materialized, draftID)
	}

	deadline := time.After(2 * time.Second)
	for {
		select {
		case event := <-subscription.Events:
			if event.SessionID == materialized {
				return
			}
		case <-deadline:
			t.Fatalf("draft subscription never received events of materialized session %q", materialized)
		}
	}
}

// TestSubscribeSessionFollowsViewPointer 验证空 sid 订阅（过渡口径）仍按
// 视图指针判定归属：旧会话的后续事件不再投递，新视图事件投递；进程类全局
// 事件（resync/exit）始终可达；会话类 kind 必须带 sid（INV-G3），不再以
// 空 sid 充当"全局会话事件"。
func TestSubscribeSessionFollowsViewPointer(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{})
	subscription, err := service.components.view.SubscribeSession("", 64)
	if err != nil {
		t.Fatalf("SubscribeSession(view): %v", err)
	}
	defer subscription.Close()

	hub, ok := service.Events.(protocol_event.SessionAwareHub)
	if !ok {
		t.Fatal("assembled event hub must support session routing")
	}
	service.sessions.SetActive("session-old")
	hub.PublishSession(assembly.EventMessageDelta, 1, "", "session-old", protocol_event.MessageDelta{MessageID: "m-before-switch"})
	// 切换/物化在 core 里都收口为 session.Domain.SetActive，视图归属随之改变。
	service.sessions.SetActive("session-new")
	hub.PublishSession(assembly.EventMessageDelta, 2, "", "session-old", protocol_event.MessageDelta{MessageID: "m-stale"})
	hub.PublishSession(assembly.EventMessageDelta, 3, "", "session-new", protocol_event.MessageDelta{MessageID: "m-new"})
	hub.PublishSession(assembly.EventResyncRequired, 4, "", "", nil)

	delivered := map[string]bool{}
	deliveredKinds := map[string]bool{}
	count := 0
	deadline := time.After(500 * time.Millisecond)
collect:
	for {
		select {
		case event := <-subscription.Events:
			count++
			if event.DeliverySeq != uint64(count) {
				t.Fatalf("delivery seq = %d, want contiguous %d", event.DeliverySeq, count)
			}
			var delta protocol_event.MessageDelta
			_ = json.Unmarshal(event.Payload, &delta)
			delivered[event.SessionID+":"+delta.MessageID] = true
			deliveredKinds[string(event.Kind)] = true
		case <-deadline:
			break collect
		}
	}
	if !delivered["session-old:m-before-switch"] {
		t.Fatal("the view's own event before the switch was dropped")
	}
	if delivered["session-old:m-stale"] {
		t.Fatal("stale-session events leaked after the view moved")
	}
	if !delivered["session-new:m-new"] {
		t.Fatal("the new view session's events never reached the subscription")
	}
	if !deliveredKinds["resync.required"] {
		t.Fatal("process-class global events must stay reachable through a view subscription")
	}
}
