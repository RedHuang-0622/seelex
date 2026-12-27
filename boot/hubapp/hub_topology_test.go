package hubapp

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store"
)

// TestAssembleHubTopologyPersistsAndRestoresRoutes 钉住 Hub 组合根装配：
// assembleHubTopology 必须真实构造 TopologyRouter / TopologyLogReader / ViewLeaseManager，
// 并将路由边与 DomainSwarm 持久化到 <dataRoot>/topology_route/routes.json，重启后冷恢复一致。
func TestAssembleHubTopologyPersistsAndRestoresRoutes(t *testing.T) {
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions-json")
	stores, err := store.OpenStores(dataRoot)
	if err != nil {
		t.Fatalf("OpenStores: %v", err)
	}
	t.Cleanup(func() { _ = stores.Router.Close() })

	router, logReader, viewLeases := assembleHubTopology(storePath, newHubEventRangeBackend(stores), time.Now)
	if router == nil || logReader == nil || viewLeases == nil {
		t.Fatal("assembleHubTopology must wire router, logReader, and viewLeases")
	}

	ctx := context.Background()
	if err := router.UpsertDomainSwarm(ctx, dto.DomainSwarm{
		ID:            "dom-prod",
		Kind:          dto.DomainKindDomain,
		Name:          "生产域",
		GatewayNodeID: "worker-gw",
		MemberNodeIDs: []string{"sub-1"},
	}); err != nil {
		t.Fatalf("UpsertDomainSwarm: %v", err)
	}
	if err := router.UpsertEdge(ctx, dto.TopologyEdge{
		FromNodeID: "worker-gw",
		ToNodeID:   "sub-1",
		Mode:       dto.EdgeModeDirect,
		Delivery:   dto.DeliveryNotify,
	}); err != nil {
		t.Fatalf("UpsertEdge: %v", err)
	}

	// 模拟重启冷恢复：重新装配应从磁盘还原 DomainSwarm 与边。
	router2, _, leases2 := assembleHubTopology(storePath, newHubEventRangeBackend(stores), time.Now)
	ego := router2.ProjectEgo("worker-gw")
	if len(ego.Outbound) != 1 || ego.Outbound[0].ToNodeID != "sub-1" {
		t.Fatalf("cold-restored ego outbound = %+v, want [worker-gw->sub-1]", ego.Outbound)
	}
	if _, ok := router2.DomainSwarm("dom-prod"); !ok {
		t.Fatal("cold-restored router missing dom-prod")
	}
	lease := leases2.Attach("ui-1", "worker-gw", 30*time.Second)
	if !leases2.IsActive("ui-1", "worker-gw") || lease.TargetNodeID != "worker-gw" {
		t.Fatalf("viewLeases Attach/IsActive failed: %+v", lease)
	}
}

func TestLoadStaticPluginCatalogScansPluginsDir(t *testing.T) {
	pluginsDir := filepath.Join("..", "..", "plugins")
	items := loadStaticPluginCatalog(pluginsDir)
	if len(items) == 0 {
		t.Fatalf("loadStaticPluginCatalog(%q) returned 0 plugins", pluginsDir)
	}
	foundSE := false
	for _, item := range items {
		if item.Name == "software-engineering" {
			foundSE = true
			if len(item.Skills) == 0 {
				t.Fatalf("software-engineering plugin should project bundled skills: %+v", item)
			}
			break
		}
	}
	if !foundSE {
		t.Fatalf("expected software-engineering in static plugin catalog, got %+v", items)
	}
}
