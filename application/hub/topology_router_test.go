package hub

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

type fakeLifecycle struct {
	terminal map[string]bool
}

func (f *fakeLifecycle) IsTerminal(nodeID string) bool {
	return f.terminal[nodeID]
}

type fakeViewLeases struct {
	active map[string]bool // observerID + "|" + targetNodeID
}

func (f *fakeViewLeases) IsActive(observerID, targetNodeID string) bool {
	return f.active[observerID+"|"+targetNodeID]
}

// TestTopologyRouterAllowsPeerMessagingAcrossSameTier（D1 红测）：
// 验证 subagent↔subagent、worker↔worker、dot↔dot 可按拓扑边直达独立 Mailbox，
// 且无拓扑边时 Route / CanRead 返回 ERR_EDGE_FORBIDDEN / false。
func TestTopologyRouterAllowsPeerMessagingAcrossSameTier(t *testing.T) {
	ctx := context.Background()
	router := NewTopologyRouter(TopologyRouterOptions{})

	pairs := [][3]string{
		{"sub-1", "sub-2", string(dto.NodeSubagent)},
		{"worker-1", "worker-2", string(dto.NodeWorker)},
		{"dot-1", "dot-2", string(dto.NodeDot)},
	}
	for _, pair := range pairs {
		from, to, kind := pair[0], pair[1], dto.TopologyNodeKind(pair[2])
		router.UpsertNode(dto.TopologyNode{ID: from, Kind: kind})
		router.UpsertNode(dto.TopologyNode{ID: to, Kind: kind})
		if err := router.UpsertEdge(ctx, dto.TopologyEdge{
			FromNodeID: from, ToNodeID: to, Mode: dto.EdgeModeDirect, Delivery: dto.DeliveryNotify,
		}); err != nil {
			t.Fatalf("UpsertEdge %s->%s: %v", from, to, err)
		}
		if err := router.UpsertEdge(ctx, dto.TopologyEdge{
			FromNodeID: to, ToNodeID: from, Mode: dto.EdgeModeDirect, Delivery: dto.DeliveryNotify,
		}); err != nil {
			t.Fatalf("UpsertEdge %s->%s: %v", to, from, err)
		}

		report, err := router.Route(ctx, dto.NotificationEnvelope{
			EventID:  "ev-" + from,
			FromNode: dto.TopologyNode{ID: from, Kind: kind},
			Kind:     "peer_note",
			Summary:  "同级结果就绪",
			LogRef:   dto.LogPointer{SessionID: from, SeqFrom: 1, SeqTo: 5, LineCount: 5},
		})
		if err != nil {
			t.Fatalf("Route %s->%s: %v", from, to, err)
		}
		if report.DeliveredAgents != 1 || report.WokenAgents != 0 {
			t.Fatalf("Route %s->%s report = %+v, want DeliveredAgents=1 WokenAgents=0", from, to, report)
		}
		if !router.CanRead(to, from) {
			t.Fatalf("CanRead(%s, %s) = false, want true", to, from)
		}
		if box := router.MailboxOf(to); len(box) != 1 || box[0].LogRef.SessionID != from {
			t.Fatalf("MailboxOf(%s) = %+v, want 1 envelope from %s", to, box, from)
		}
	}

	// 无边节点不可路由、不可越权读。
	if _, err := router.Route(ctx, dto.NotificationEnvelope{
		EventID:  "ev-isolated",
		FromNode: dto.TopologyNode{ID: "stranger", Kind: dto.NodeSubagent},
		Kind:     "peer_note",
		Summary:  "无边尝试",
	}); !errors.Is(err, ErrEdgeForbidden) {
		t.Fatalf("isolated Route err = %v, want ErrEdgeForbidden", err)
	}
	if router.CanRead("sub-1", "worker-1") {
		t.Fatal("CanRead across unrelated nodes without edge must be false")
	}
}

// TestTopologyBroadcastFanoutAndNoEchoInvariant（D2 红测）：
// 验证 1→N 广播按 MaxFanoutWake 限流（超限降级 notify），且由广播触发的回合
// 禁止二次广播（返回 ErrEchoBroadcastForbidden）。
func TestTopologyBroadcastFanoutAndNoEchoInvariant(t *testing.T) {
	ctx := context.Background()
	var woken []string
	router := NewTopologyRouter(TopologyRouterOptions{
		MaxFanoutWake: 2,
		WakeScheduler: func(targetNodeID, _ string) { woken = append(woken, targetNodeID) },
	})
	router.UpsertNode(dto.TopologyNode{ID: "worker-src", Kind: dto.NodeWorker})
	for i := 1; i <= 4; i++ {
		target := fmt.Sprintf("sub-%d", i)
		router.UpsertNode(dto.TopologyNode{ID: target, Kind: dto.NodeSubagent})
		if err := router.UpsertEdge(ctx, dto.TopologyEdge{
			FromNodeID: "worker-src", ToNodeID: target,
			Mode: dto.EdgeModeBroadcast, Delivery: dto.DeliveryWake, AutoPublish: true,
		}); err != nil {
			t.Fatalf("UpsertEdge: %v", err)
		}
	}

	report, err := router.Route(ctx, dto.NotificationEnvelope{
		EventID:  "ev-bcast",
		FromNode: dto.TopologyNode{ID: "worker-src", Kind: dto.NodeWorker},
		Kind:     "turn_done",
		Summary:  "1对4广播测试",
		LogRef:   dto.LogPointer{SessionID: "worker-src", SeqFrom: 10, SeqTo: 20, LineCount: 11},
	})
	if err != nil {
		t.Fatalf("Route broadcast: %v", err)
	}
	if report.DeliveredAgents != 4 || report.WokenAgents != 2 || len(woken) != 2 || len(report.Downgraded) != 2 {
		t.Fatalf("broadcast fanout report=%+v woken=%v, want delivered=4 woken=2 downgraded=2", report, woken)
	}

	// no_echo_broadcast：由广播触发的回合再次发起 1→N 广播必须被结构性拒绝。
	if _, err := router.Route(ctx, dto.NotificationEnvelope{
		EventID:              "ev-echo",
		FromNode:             dto.TopologyNode{ID: "worker-src", Kind: dto.NodeWorker},
		Kind:                 "turn_done",
		Summary:              "二次广播回声",
		TriggeredByBroadcast: true,
	}); !errors.Is(err, ErrEchoBroadcastForbidden) {
		t.Fatalf("echo broadcast err = %v, want ErrEchoBroadcastForbidden", err)
	}
}

// TestTopologyCycleDowngradesToNotifyAtMaxHops（D3 红测）：
// 验证 A↔B 环形边达 max_hops=4 自动降级为 notify 并触发告警；
// 对已终结节点投递返回 target_closed 且绝不唤醒复活。
func TestTopologyCycleDowngradesToNotifyAtMaxHops(t *testing.T) {
	ctx := context.Background()
	var warnings []string
	var woken []string
	router := NewTopologyRouter(TopologyRouterOptions{
		MaxHops:       4,
		Lifecycle:     &fakeLifecycle{terminal: map[string]bool{"sub-closed": true}},
		WakeScheduler: func(target, _ string) { woken = append(woken, target) },
		OnWarning:     func(code string, _ dto.NotificationEnvelope, _ dto.TopologyEdge) { warnings = append(warnings, code) },
	})
	_ = router.UpsertEdge(ctx, dto.TopologyEdge{FromNodeID: "sub-a", ToNodeID: "sub-b", Delivery: dto.DeliveryWake})
	_ = router.UpsertEdge(ctx, dto.TopologyEdge{FromNodeID: "sub-a", ToNodeID: "sub-closed", Delivery: dto.DeliveryWake})

	report, err := router.Route(ctx, dto.NotificationEnvelope{
		EventID:  "ev-hop4",
		FromNode: dto.TopologyNode{ID: "sub-a", Kind: dto.NodeSubagent},
		Kind:     "ping",
		Summary:  "第 4 跳回环",
		HopCount: 4,
	})
	if err != nil {
		t.Fatalf("Route at max_hops: %v", err)
	}
	if report.DeliveredAgents != 1 || report.WokenAgents != 0 || len(woken) != 0 {
		t.Fatalf("expected hop limit downgrade to notify (no wake), got report=%+v woken=%v", report, woken)
	}
	if len(warnings) != 1 || warnings[0] != "topology.hop_limit_downgraded" {
		t.Fatalf("expected hop_limit_downgraded warning, got %v", warnings)
	}
	if len(report.Rejected) != 1 || report.Rejected[0].TargetNodeID != "sub-closed" || report.Rejected[0].Reason != dto.ErrCodeTargetClosed {
		t.Fatalf("expected target_closed rejection, got %+v", report.Rejected)
	}
}

// TestDomainZoneIsolatesCrossDomainAndRoutesViaGateway（D5 红测）：
// 验证 DomainSwarm 局域网隔离：同域子代理可自由直连，跨域成员直连返回 cross_domain_forbidden，
// 跨领域信息只能经由唯一出口网关（GatewayNodeID）转发；突破状态自动扇出下游域网关。
func TestDomainZoneIsolatesCrossDomainAndRoutesViaGateway(t *testing.T) {
	ctx := context.Background()
	router := NewTopologyRouter(TopologyRouterOptions{})

	if err := router.UpsertDomainSwarm(ctx, dto.DomainSwarm{
		ID:            "dom-a",
		Kind:          dto.DomainKindDomain,
		Name:          "领域 A",
		GatewayNodeID: "worker-a",
		MemberNodeIDs: []string{"sub-a1", "sub-a2"},
	}); err != nil {
		t.Fatalf("UpsertDomainSwarm dom-a: %v", err)
	}
	if err := router.UpsertDomainSwarm(ctx, dto.DomainSwarm{
		ID:            "dom-b",
		Kind:          dto.DomainKindDomain,
		Name:          "领域 B",
		GatewayNodeID: "worker-b",
		MemberNodeIDs: []string{"sub-b1"},
		DependsOn:     []dto.DomainDependency{{TargetID: "dom-a", EdgeKind: dto.DomainEdgeBlocks}},
	}); err != nil {
		t.Fatalf("UpsertDomainSwarm dom-b: %v", err)
	}

	// 同域边 sub-a1 -> sub-a2（应放行）+ 跨域直连边 sub-a1 -> sub-b1（应被 cross_domain_forbidden 拒绝）。
	_ = router.UpsertEdge(ctx, dto.TopologyEdge{FromNodeID: "sub-a1", ToNodeID: "sub-a2", Delivery: dto.DeliveryNotify})
	_ = router.UpsertEdge(ctx, dto.TopologyEdge{FromNodeID: "sub-a1", ToNodeID: "sub-b1", Delivery: dto.DeliveryNotify})

	report, err := router.Route(ctx, dto.NotificationEnvelope{
		EventID:  "ev-lan",
		FromNode: dto.TopologyNode{ID: "sub-a1", Kind: dto.NodeSubagent, DomainID: "dom-a"},
		Kind:     "peer_note",
		Summary:  "域内互通与跨域拦截",
	})
	if err != nil {
		t.Fatalf("Route LAN test: %v", err)
	}
	if report.DeliveredAgents != 1 {
		t.Fatalf("同域成员 sub-a2 应放行（DeliveredAgents=1），实际 %+v", report)
	}
	if len(report.Rejected) != 1 || report.Rejected[0].TargetNodeID != "sub-b1" || report.Rejected[0].Reason != dto.ErrCodeCrossDomainForbidden {
		t.Fatalf("跨域直连 sub-b1 必须返回 cross_domain_forbidden，实际 %+v", report.Rejected)
	}

	// 领域 A 突破 → 自动经由唯一出口网关 worker-a 通知下游依赖域 B 的网关 worker-b。
	brkReport, err := router.NotifyDomainBreakthrough(ctx, "dom-a", "接口契约已冻结", dto.LogPointer{
		SessionID: "worker-a", SeqFrom: 20, SeqTo: 30, LineCount: 11,
	})
	if err != nil {
		t.Fatalf("NotifyDomainBreakthrough: %v", err)
	}
	if brkReport.DeliveredAgents != 1 {
		t.Fatalf("领域突破应自动投递给下游网关 worker-b，实际 %+v", brkReport)
	}
	box := router.MailboxOf("worker-b")
	if len(box) != 1 || box[0].Kind != "domain_breakthrough" || box[0].FromNode.ID != "worker-a" {
		t.Fatalf("worker-b 收件箱异常：%+v", box)
	}
	sw, ok := router.DomainSwarm("dom-a")
	if !ok || sw.Status != dto.DomainStatusBreakthrough {
		t.Fatalf("dom-a 状态应更新为 breakthrough，实际 %+v", sw)
	}
}

func TestTopologyRouterUIViewLeaseGateAndConcurrentStress(t *testing.T) {
	ctx := context.Background()
	leases := &fakeViewLeases{active: map[string]bool{"ui-1|worker-1": true}}
	var uiPushes int
	var uiMu sync.Mutex
	router := NewTopologyRouter(TopologyRouterOptions{
		ViewLeases: leases,
		UIPusher: func(string, dto.NotificationEnvelope) {
			uiMu.Lock()
			uiPushes++
			uiMu.Unlock()
		},
	})
	router.UpsertNode(dto.TopologyNode{ID: "worker-1", Kind: dto.NodeWorker})
	router.UpsertNode(dto.TopologyNode{ID: "ui-1", Kind: dto.NodeUIView})
	router.UpsertNode(dto.TopologyNode{ID: "ui-cold", Kind: dto.NodeUIView})
	_ = router.UpsertEdge(ctx, dto.TopologyEdge{FromNodeID: "worker-1", ToNodeID: "ui-1", ToKind: dto.NodeUIView})
	_ = router.UpsertEdge(ctx, dto.TopologyEdge{FromNodeID: "worker-1", ToNodeID: "ui-cold", ToKind: dto.NodeUIView})

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rep, err := router.Route(ctx, dto.NotificationEnvelope{
				EventID:  fmt.Sprintf("ev-%d", idx),
				FromNode: dto.TopologyNode{ID: "worker-1", Kind: dto.NodeWorker},
				Kind:     "turn_done",
				Summary:  "并发推送",
			})
			if err != nil {
				t.Errorf("concurrent Route %d: %v", idx, err)
			}
			if rep.DeliveredUI != 1 {
				t.Errorf("expected only active ui-1 delivered (1), got %d", rep.DeliveredUI)
			}
		}(i)
	}
	wg.Wait()
	if uiPushes != 16 {
		t.Fatalf("uiPushes = %d, want 16 (ui-cold must receive 0)", uiPushes)
	}
}

func BenchmarkTopologyRouterRoute1to8(b *testing.B) {
	ctx := context.Background()
	router := NewTopologyRouter(TopologyRouterOptions{})
	router.UpsertNode(dto.TopologyNode{ID: "src", Kind: dto.NodeWorker})
	for i := 0; i < 8; i++ {
		target := fmt.Sprintf("sub-%d", i)
		router.UpsertNode(dto.TopologyNode{ID: target, Kind: dto.NodeSubagent})
		_ = router.UpsertEdge(ctx, dto.TopologyEdge{FromNodeID: "src", ToNodeID: target, Mode: dto.EdgeModeBroadcast})
	}
	env := dto.NotificationEnvelope{
		EventID:  "bench",
		FromNode: dto.TopologyNode{ID: "src", Kind: dto.NodeWorker},
		Kind:     "turn_done",
		Summary:  "bench summary",
		LogRef:   dto.LogPointer{SessionID: "src", SeqFrom: 1, SeqTo: 10, LineCount: 10},
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := router.Route(ctx, env); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEgoTopologyProject1Hop(b *testing.B) {
	ctx := context.Background()
	router := NewTopologyRouter(TopologyRouterOptions{})
	for i := 0; i < 100; i++ {
		id := fmt.Sprintf("node-%d", i)
		router.UpsertNode(dto.TopologyNode{ID: id, Kind: dto.NodeSubagent})
		if i > 0 {
			_ = router.UpsertEdge(ctx, dto.TopologyEdge{FromNodeID: fmt.Sprintf("node-%d", i-1), ToNodeID: id})
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = router.ProjectEgo("node-50")
	}
}
