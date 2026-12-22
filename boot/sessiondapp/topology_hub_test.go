package sessiondapp

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type fakeTopologyCaller struct {
	calls []string
}

func (f *fakeTopologyCaller) Call(method string, _ any, out any) error {
	f.calls = append(f.calls, method)
	if out == nil {
		return nil
	}
	switch method {
	case contracthub.MethodTopologyNotify:
		raw, _ := json.Marshal(dto.RouteReport{DeliveredAgents: 1})
		return json.Unmarshal(raw, out)
	case contracthub.MethodTopologyLogRead:
		raw, _ := json.Marshal(dto.ReadLogSlice{
			SessionID: "s-up",
			Watermark: 1,
			Lines:     []dto.TopologyLogLine{{Seq: 1, Role: "assistant", Content: "ok"}},
		})
		return json.Unmarshal(raw, out)
	case contracthub.MethodTopologyDomainBreakthrough:
		raw, _ := json.Marshal(dto.RouteReport{DeliveredAgents: 2})
		return json.Unmarshal(raw, out)
	case contracthub.MethodTopologyEgo:
		raw, _ := json.Marshal(dto.EgoTopologyView{Self: dto.TopologyNode{ID: "s-1"}})
		return json.Unmarshal(raw, out)
	}
	return nil
}

func TestDotStewardToolWhitelistIncludesTopologyTools(t *testing.T) {
	wl := DotStewardToolWhitelist()
	for _, tool := range []string{"domain_swarm", "topology_send", "topology_broadcast", "read_topology_log"} {
		if _, ok := wl[tool]; !ok {
			t.Fatalf("DotStewardToolWhitelist missing %q", tool)
		}
	}
}

func TestTopologyHubAdapterRPCDispatch(t *testing.T) {
	ctx := context.Background()
	adapter := newTopologyHubAdapter()
	if _, err := adapter.Route(ctx, dto.NotificationEnvelope{Summary: "unbound"}); err == nil {
		t.Fatal("unbound topology adapter must fail explicitly")
	}
	caller := &fakeTopologyCaller{}
	adapter.BindHub(caller)

	report, err := adapter.Route(ctx, dto.NotificationEnvelope{Summary: "hi"})
	if err != nil || report.DeliveredAgents != 1 {
		t.Fatalf("Route = %+v err=%v", report, err)
	}
	if err := adapter.UpsertDomainSwarm(ctx, dto.DomainSwarm{ID: "d-1", GatewayNodeID: "s-1"}); err != nil {
		t.Fatalf("UpsertDomainSwarm: %v", err)
	}
	bt, err := adapter.NotifyDomainBreakthrough(ctx, "d-1", "ready", dto.LogPointer{SessionID: "s-1"})
	if err != nil || bt.DeliveredAgents != 2 {
		t.Fatalf("NotifyDomainBreakthrough = %+v err=%v", bt, err)
	}
	slice, err := adapter.ReadRange(ctx, "s-1", "s-up", 1, 1)
	if err != nil || len(slice.Lines) != 1 {
		t.Fatalf("ReadRange = %+v err=%v", slice, err)
	}
}

func TestWorkerSessionAssemblyExposesTopologyToolsViaSharedRouter(t *testing.T) {
	storePath := t.TempDir()
	topoHub := newTopologyHubAdapter()
	rt, err := initRuntime(storePath)
	if err != nil {
		t.Fatalf("initRuntime: %v", err)
	}
	defer rt.Shutdown()
	rt.SetTopologyPorts(topoHub, topoHub, func(context.Context) dto.TopologyNode {
		return dto.TopologyNode{ID: "s-worker-1", Kind: dto.NodeWorker}
	})
	rt.RegisterBuiltins()

	registered := map[string]bool{}
	for _, spec := range rt.AllTools() {
		registered[spec.Name] = true
	}
	for _, tool := range []string{"domain_swarm", "topology_send", "topology_broadcast", "read_topology_log"} {
		if !registered[tool] {
			t.Fatalf("worker runtime missing shared topology tool %q", tool)
		}
	}
}
