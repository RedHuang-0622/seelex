package hub

import (
	"context"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// TestUIViewLeaseSuppressesColdPushAndExpiresWithoutAck（D6 红测）：
// 冷态节点（未 attach）收到 100 条事件时 UI 推送帧严格为 0；
// view.attach 后开始推送；cursor.ack 续租保活；停止 ack 超 TTL 后自动摘边停推。
func TestUIViewLeaseSuppressesColdPushAndExpiresWithoutAck(t *testing.T) {
	now := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	var expired []dto.ViewLease
	leases := NewViewLeaseManager(clock, func(l dto.ViewLease) { expired = append(expired, l) })

	var uiPushes int
	router := NewTopologyRouter(TopologyRouterOptions{
		ViewLeases: leases,
		UIPusher:   func(string, dto.NotificationEnvelope) { uiPushes++ },
		Now:        clock,
	})
	ctx := context.Background()
	router.UpsertNode(dto.TopologyNode{ID: "worker-cold", Kind: dto.NodeWorker})
	router.UpsertNode(dto.TopologyNode{ID: "ui-browser-1", Kind: dto.NodeUIView})
	_ = router.UpsertEdge(ctx, dto.TopologyEdge{
		FromNodeID: "worker-cold", ToNodeID: "ui-browser-1", ToKind: dto.NodeUIView,
	})

	// 1. 冷态（未 attach）：产出 100 条事件，UI 推送帧必须为 0。
	for i := 0; i < 100; i++ {
		rep, err := router.Route(ctx, dto.NotificationEnvelope{
			EventID:  "cold",
			FromNode: dto.TopologyNode{ID: "worker-cold", Kind: dto.NodeWorker},
			Kind:     "delta",
			Summary:  "cold output",
		})
		if err != nil {
			t.Fatalf("cold Route %d: %v", i, err)
		}
		if rep.DeliveredUI != 0 {
			t.Fatalf("cold node must deliver 0 UI frames, got %d", rep.DeliveredUI)
		}
	}
	if uiPushes != 0 {
		t.Fatalf("cold uiPushes = %d, want 0", uiPushes)
	}

	// 2. 点开节点 view.attach（30s TTL）→ 推送生效。
	leases.Attach("ui-browser-1", "worker-cold", 30*time.Second)
	if _, err := router.Route(ctx, dto.NotificationEnvelope{
		EventID:  "live-1",
		FromNode: dto.TopologyNode{ID: "worker-cold", Kind: dto.NodeWorker},
		Kind:     "delta",
		Summary:  "live output",
	}); err != nil {
		t.Fatalf("live Route: %v", err)
	}
	if uiPushes != 1 {
		t.Fatalf("after attach uiPushes = %d, want 1", uiPushes)
	}

	// 3. 20s 后回发 cursor.ack(seq=42) 续租 30s → 第 40s 仍活跃。
	now = now.Add(20 * time.Second)
	renewed, ok := leases.Renew("ui-browser-1", "worker-cold", 42, 30*time.Second)
	if !ok || renewed.AppliedSeq != 42 {
		t.Fatalf("Renew failed: ok=%v lease=%+v", ok, renewed)
	}
	now = now.Add(20 * time.Second) // t = 40s < 50s
	if !leases.IsActive("ui-browser-1", "worker-cold") {
		t.Fatal("lease should still be active at t=40s after renew at t=20s")
	}

	// 4. 停止 ack，推进到 t = 51s → SweepExpired 自动摘边，后续推送回归 0。
	now = now.Add(11 * time.Second)
	swept := leases.SweepExpired(now)
	if len(swept) != 1 || len(expired) != 1 {
		t.Fatalf("expected 1 expired lease, swept=%d cb=%d", len(swept), len(expired))
	}
	if leases.IsActive("ui-browser-1", "worker-cold") {
		t.Fatal("expired lease must not be active")
	}
	_, _ = router.Route(ctx, dto.NotificationEnvelope{
		EventID:  "after-expire",
		FromNode: dto.TopologyNode{ID: "worker-cold", Kind: dto.NodeWorker},
		Kind:     "delta",
		Summary:  "after expire",
	})
	if uiPushes != 1 {
		t.Fatalf("after expire uiPushes = %d, want 1 (no push after expiry)", uiPushes)
	}
}
