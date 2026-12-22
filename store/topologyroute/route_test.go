package topologyroute

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestStoreRoutesAndDomainSwarmRoundTrip(t *testing.T) {
	st := New(t.TempDir())
	ctx := context.Background()

	snap, err := st.UpsertEdge(ctx, dto.TopologyEdge{
		FromNodeID: "sub-a",
		ToNodeID:   "sub-b",
		Mode:       dto.EdgeModeDirect,
		Delivery:   dto.DeliveryNotify,
		DomainID:   "dom-auth",
	})
	if err != nil {
		t.Fatalf("UpsertEdge: %v", err)
	}
	if snap.Version != 1 || len(snap.Edges) != 1 {
		t.Fatalf("unexpected snap after UpsertEdge: %+v", snap)
	}

	snap, err = st.UpsertDomainSwarm(ctx, dto.DomainSwarm{
		ID:            "dom-auth",
		Kind:          dto.DomainKindDomain,
		Name:          "认证领域",
		GatewayNodeID: "worker-auth",
		MemberNodeIDs: []string{"sub-a", "sub-b"},
		DependsOn:     []dto.DomainDependency{{TargetID: "dom-core", EdgeKind: dto.DomainEdgeBlocks}},
	})
	if err != nil {
		t.Fatalf("UpsertDomainSwarm: %v", err)
	}
	if snap.Version != 2 || len(snap.DomainSwarms) != 1 {
		t.Fatalf("unexpected snap after UpsertDomainSwarm: %+v", snap)
	}

	loaded, err := st.LoadRoutes(ctx)
	if err != nil {
		t.Fatalf("LoadRoutes: %v", err)
	}
	if loaded.Version != 2 || len(loaded.Edges) != 1 || len(loaded.DomainSwarms) != 1 {
		t.Fatalf("LoadRoutes mismatch: %+v", loaded)
	}

	removed, err := st.RemoveEdge(ctx, snap.Edges[0].ID)
	if err != nil {
		t.Fatalf("RemoveEdge: %v", err)
	}
	if len(removed.Edges) != 0 {
		t.Fatalf("expected 0 edges after RemoveEdge, got %d", len(removed.Edges))
	}
}

func TestStoreMailboxConcurrentAppendAndPathSafety(t *testing.T) {
	st := New(t.TempDir())
	ctx := context.Background()

	if err := st.AppendMailbox(ctx, "../escape", dto.NotificationEnvelope{EventID: "e0"}); err == nil {
		t.Fatal("expected path traversal node_id to be rejected")
	}

	longSummary := strings.Repeat("长摘要", 120)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if err := st.AppendMailbox(ctx, "sub-target", dto.NotificationEnvelope{
				EventID:  "ev",
				FromNode: dto.TopologyNode{ID: "sub-src", Kind: dto.NodeSubagent},
				Kind:     "turn_done",
				Summary:  longSummary,
				LogRef:   dto.LogPointer{SessionID: "s-1", SeqFrom: 1, SeqTo: 10, LineCount: 10},
			}); err != nil {
				t.Errorf("AppendMailbox %d: %v", idx, err)
			}
		}(i)
	}
	wg.Wait()

	rows, err := st.ListMailbox(ctx, "sub-target", 0)
	if err != nil {
		t.Fatalf("ListMailbox: %v", err)
	}
	if len(rows) != 8 {
		t.Fatalf("ListMailbox len = %d, want 8", len(rows))
	}
	if len(rows[0].Summary) > dto.MaxNotificationSummaryBytes {
		t.Fatalf("summary bytes = %d, want <= %d", len(rows[0].Summary), dto.MaxNotificationSummaryBytes)
	}
}
