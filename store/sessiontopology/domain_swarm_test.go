package sessiontopology

import (
	"encoding/json"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// TestLegacyMilestonesCompatibleWithDomainSwarms 钉住旧盘面 session_topology.json
// （仅有 milestones、无 domain_swarms、无 kind）能够无损提升为 kind=milestone 的
// DomainSwarm，且 DomainSwarm 也能无损投影回 SessionMilestone。
func TestLegacyMilestonesCompatibleWithDomainSwarms(t *testing.T) {
	legacyJSON := `{
		"milestones": [
			{"id": "ms-1", "title": "协议契约", "status": "done"},
			{"id": "ms-2", "title": "核心路由", "depends_on": ["ms-1"], "status": "active"}
		]
	}`
	var topo Topology
	if err := json.Unmarshal([]byte(legacyJSON), &topo); err != nil {
		t.Fatalf("unmarshal legacy topology: %v", err)
	}
	norm, err := topo.Normalize()
	if err != nil {
		t.Fatalf("Normalize legacy topology: %v", err)
	}
	swarms := norm.EffectiveDomainSwarms()
	if len(swarms) != 2 {
		t.Fatalf("EffectiveDomainSwarms len = %d, want 2", len(swarms))
	}
	if swarms[0].Kind != dto.DomainKindMilestone || swarms[1].Kind != dto.DomainKindMilestone {
		t.Fatalf("legacy milestone must default to kind=milestone, got %+v", swarms)
	}
	if len(swarms[1].DependsOn) != 1 || swarms[1].DependsOn[0].TargetID != "ms-1" {
		t.Fatalf("legacy depends_on lost: %+v", swarms[1].DependsOn)
	}

	// 新增 DomainSwarm（module/domain）应可通过 ProjectedMilestones 无损投影。
	norm.DomainSwarms = append(norm.DomainSwarms, dto.DomainSwarm{
		ID:            "dom-storage",
		Kind:          dto.DomainKindModule,
		Name:          "存储层",
		GatewayNodeID: "worker-storage",
		MemberNodeIDs: []string{"sub-s1", "sub-s2"},
		DependsOn:     []dto.DomainDependency{{TargetID: "ms-1", EdgeKind: dto.DomainEdgeContractFrom}},
		Status:        dto.DomainStatusBreakthrough,
	})
	norm, err = norm.Normalize()
	if err != nil {
		t.Fatalf("Normalize with DomainSwarm: %v", err)
	}
	projected := norm.ProjectedMilestones()
	if len(projected) != 3 {
		t.Fatalf("ProjectedMilestones len = %d, want 3", len(projected))
	}
	found := false
	for _, m := range projected {
		if m.ID == "dom-storage" && m.Title == "存储层" && m.Status == string(dto.DomainStatusBreakthrough) {
			found = true
		}
	}
	if !found {
		t.Fatalf("DomainSwarm did not project into milestone view: %+v", projected)
	}
}
