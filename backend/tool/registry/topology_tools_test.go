package registry

import (
	"context"
	"encoding/json"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

type stubRangeBackend struct {
	watermark uint64
	lines     []dto.TopologyLogLine
}

func (s *stubRangeBackend) ReadEventRange(_ context.Context, _ string, seqFrom, seqTo uint64) ([]dto.TopologyLogLine, uint64, error) {
	var out []dto.TopologyLogLine
	for _, l := range s.lines {
		if l.Seq >= seqFrom && (seqTo == 0 || l.Seq <= seqTo) {
			out = append(out, l)
		}
	}
	return out, s.watermark, nil
}

func TestTopologyToolsEndToEnd(t *testing.T) {
	ctx := context.Background()
	tr := apphub.NewTopologyRouter(apphub.TopologyRouterOptions{})
	_ = tr.UpsertEdge(ctx, dto.TopologyEdge{FromNodeID: "worker-a", ToNodeID: "worker-b", Delivery: dto.DeliveryNotify})
	_ = tr.UpsertEdge(ctx, dto.TopologyEdge{FromNodeID: "worker-b", ToNodeID: "worker-a", Delivery: dto.DeliveryNotify})
	lr := apphub.NewTopologyLogReader(tr.CanRead, &stubRangeBackend{
		watermark: 1,
		lines:     []dto.TopologyLogLine{{Seq: 1, Role: "assistant", Content: "done"}},
	})

	handlers := map[string]func(context.Context, string) (string, error){}
	router := NewRouter(Deps{
		RegisterTool: func(name, _ string, _ map[string]interface{}, h func(context.Context, string) (string, error)) {
			handlers[name] = h
		},
		TopologyRouter:   tr,
		TopologyLogs:     lr,
		TopologySelfNode: func(context.Context) dto.TopologyNode { return dto.TopologyNode{ID: "worker-a", Kind: dto.NodeWorker} },
	})
	router.RegisterTopologyTools()

	for _, name := range []string{toolTopologySend, toolTopologyBroadcast, toolReadTopologyLog, toolDomainSwarm} {
		if handlers[name] == nil {
			t.Fatalf("tool %s not registered", name)
		}
	}

	if _, err := handlers[toolTopologySend](ctx, `{"summary":"hello peer","seq_from":1,"seq_to":3}`); err != nil {
		t.Fatalf("topology_send: %v", err)
	}
	if len(tr.MailboxOf("worker-b")) != 1 {
		t.Fatalf("worker-b mailbox len = %d, want 1", len(tr.MailboxOf("worker-b")))
	}

	raw, err := handlers[toolReadTopologyLog](ctx, `{"session_id":"worker-b","seq_from":1,"seq_to":1}`)
	if err != nil {
		t.Fatalf("read_topology_log: %v", err)
	}
	var slice dto.ReadLogSlice
	if err := json.Unmarshal([]byte(raw), &slice); err != nil || len(slice.Lines) != 1 {
		t.Fatalf("read_topology_log result = %s err=%v", raw, err)
	}

	if _, err := handlers[toolDomainSwarm](ctx, `{"id":"dom-1","kind":"domain","name":"核心域","gateway_node_id":"worker-a","status":"active"}`); err != nil {
		t.Fatalf("domain_swarm: %v", err)
	}
	if _, ok := tr.DomainSwarm("dom-1"); !ok {
		t.Fatal("domain_swarm dom-1 not persisted in router")
	}
}

func TestTopologyToolSchemasCleanAndPointToPoint(t *testing.T) {
	ctx := context.Background()
	tr := apphub.NewTopologyRouter(apphub.TopologyRouterOptions{})
	_ = tr.UpsertEdge(ctx, dto.TopologyEdge{FromNodeID: "worker-a", ToNodeID: "worker-b", Delivery: dto.DeliveryNotify})
	_ = tr.UpsertEdge(ctx, dto.TopologyEdge{FromNodeID: "worker-a", ToNodeID: "worker-c", Delivery: dto.DeliveryNotify})
	lr := apphub.NewTopologyLogReader(tr.CanRead, &stubRangeBackend{watermark: 1})

	handlers := map[string]func(context.Context, string) (string, error){}
	schemas := map[string]map[string]interface{}{}
	descs := map[string]string{}
	router := NewRouter(Deps{
		RegisterTool: func(name, desc string, schema map[string]interface{}, h func(context.Context, string) (string, error)) {
			handlers[name] = h
			schemas[name] = schema
			descs[name] = desc
		},
		TopologyRouter:   tr,
		TopologyLogs:     lr,
		TopologySelfNode: func(context.Context) dto.TopologyNode { return dto.TopologyNode{ID: "worker-a", Kind: dto.NodeWorker} },
	})
	router.RegisterTopologyTools()

	sendProps := schemas[toolTopologySend]["properties"].(map[string]interface{})
	if _, ok := sendProps["target_node_id"]; !ok {
		t.Fatal("topology_send schema missing target_node_id")
	}
	for _, forbidden := range []string{"hop_count", "triggered_by_broadcast"} {
		if _, ok := sendProps[forbidden]; ok {
			t.Fatalf("topology_send schema must not expose internal field %q", forbidden)
		}
	}

	bcastProps := schemas[toolTopologyBroadcast]["properties"].(map[string]interface{})
	for _, forbidden := range []string{"target_node_id", "hop_count", "triggered_by_broadcast"} {
		if _, ok := bcastProps[forbidden]; ok {
			t.Fatalf("topology_broadcast schema must not expose %q", forbidden)
		}
	}

	if _, err := handlers[toolTopologySend](ctx, `{"target_node_id":"worker-b","summary":"point-to-point only"}`); err != nil {
		t.Fatalf("topology_send target_node_id: %v", err)
	}
	if len(tr.MailboxOf("worker-b")) != 1 {
		t.Fatalf("worker-b mailbox len = %d, want 1", len(tr.MailboxOf("worker-b")))
	}
	if len(tr.MailboxOf("worker-c")) != 0 {
		t.Fatalf("worker-c mailbox len = %d, want 0 (point-to-point send must not leak to other edges)", len(tr.MailboxOf("worker-c")))
	}
}

func TestDomainSwarmAutoResolvesSelfGatewayAndMembers(t *testing.T) {
	ctx := context.Background()
	tr := apphub.NewTopologyRouter(apphub.TopologyRouterOptions{})
	handlers := map[string]func(context.Context, string) (string, error){}
	router := NewRouter(Deps{
		RegisterTool: func(name, _ string, _ map[string]interface{}, h func(context.Context, string) (string, error)) {
			handlers[name] = h
		},
		TopologyRouter: tr,
		TopologySelfNode: func(context.Context) dto.TopologyNode {
			return dto.TopologyNode{ID: "s-worker-real-42", Kind: dto.NodeWorker}
		},
	})
	router.RegisterTopologyTools()

	for _, tc := range []struct {
		name string
		args string
		id   string
	}{
		{"empty_gateway", `{"id":"dom-empty","kind":"domain","name":"前端域","status":"active"}`, "dom-empty"},
		{"literal_self", `{"id":"dom-self","kind":"domain","name":"后端域","gateway_node_id":"SELF","member_node_ids":["self","worker-2","s-worker-real-42"],"status":"active"}`, "dom-self"},
	} {
		raw, err := handlers[toolDomainSwarm](ctx, tc.args)
		if err != nil {
			t.Fatalf("%s: domain_swarm failed: %v", tc.name, err)
		}
		var resp struct {
			OK            bool     `json:"ok"`
			GatewayNodeID string   `json:"gateway_node_id"`
			MemberNodeIDs []string `json:"member_node_ids"`
		}
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			t.Fatalf("%s: decode resp: %v", tc.name, err)
		}
		if resp.GatewayNodeID != "s-worker-real-42" {
			t.Fatalf("%s: resp gateway_node_id = %q, want s-worker-real-42", tc.name, resp.GatewayNodeID)
		}
		stored, ok := tr.DomainSwarm(tc.id)
		if !ok {
			t.Fatalf("%s: swarm %q not stored", tc.name, tc.id)
		}
		if stored.GatewayNodeID != "s-worker-real-42" {
			t.Fatalf("%s: stored gateway_node_id = %q, want s-worker-real-42 (must never persist literal self)", tc.name, stored.GatewayNodeID)
		}
		for _, m := range stored.MemberNodeIDs {
			if m == "self" || m == "SELF" {
				t.Fatalf("%s: member_node_ids still contains literal %q: %v", tc.name, m, stored.MemberNodeIDs)
			}
		}
	}
}
