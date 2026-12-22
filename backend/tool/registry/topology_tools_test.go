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
