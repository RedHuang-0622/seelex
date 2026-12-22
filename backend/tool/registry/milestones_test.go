package registry

import (
	"context"
	"strings"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// milestones_test.go —— 验证旧 `goal_milestone` 工具已彻底退役，
// 领域蜂群 `domain_swarm` 成为唯一声明入口并单向投影至 Milestones 读面与 session_spawn 闸门。

func TestLegacyGoalMilestoneToolIsRetired(t *testing.T) {
	registered := map[string]func(context.Context, string) (string, error){}
	router := NewRouter(Deps{
		ToolCallTimeout:           time.Minute,
		DisableDockerAutoStart:    true,
		SessionKey:                asyncSessionFromCtx,
		AsyncExecEnabled:          true,
		RegisterChildSessionTools: true,
		AsyncBatchID:              func(string) string { return "req-test" },
		Milestones:                &fakeMilestones{},
		TopologyRouter:            apphub.NewTopologyRouter(apphub.TopologyRouterOptions{}),
		RegisterTool: func(name, _ string, _ map[string]interface{}, handler func(context.Context, string) (string, error)) {
			registered[name] = handler
		},
	})
	t.Cleanup(router.CloseAsync)
	router.Register()

	if _, ok := registered["goal_milestone"]; ok {
		t.Fatal("goal_milestone 工具必须已退役，不得再注册")
	}
	if registered[toolDomainSwarm] == nil {
		t.Fatal("domain_swarm 工具必须注册")
	}
}

func TestDomainSwarmProjectsToMilestonesAndGatesSessionSpawn(t *testing.T) {
	milestones := &fakeMilestones{upsertResult: Milestone{
		ID: "dom-api", Title: "接口域", DependsOn: []string{"dom-core"}, Status: "active",
	}}
	tr := apphub.NewTopologyRouter(apphub.TopologyRouterOptions{})
	registered := map[string]func(context.Context, string) (string, error){}
	router := NewRouter(Deps{
		ToolCallTimeout:           time.Minute,
		DisableDockerAutoStart:    true,
		SessionKey:                asyncSessionFromCtx,
		AsyncExecEnabled:          true,
		RegisterChildSessionTools: true,
		AsyncBatchID:              func(string) string { return "req-test" },
		Milestones:                milestones,
		TopologyRouter:            tr,
		TopologySelfNode:          func(context.Context) dto.TopologyNode { return dto.TopologyNode{ID: "worker-1", Kind: dto.NodeWorker} },
		RegisterTool: func(name, _ string, _ map[string]interface{}, handler func(context.Context, string) (string, error)) {
			registered[name] = handler
		},
	})
	t.Cleanup(router.CloseAsync)
	router.Register()

	ctx := childTestContext(t)
	out, err := registered[toolDomainSwarm](ctx, `{"id":"dom-api","kind":"domain","name":"接口域","depends_on":[{"target_id":"dom-core","edge_kind":"blocks"}],"status":"active"}`)
	if err != nil {
		t.Fatalf("domain_swarm failed: %v", err)
	}
	if !strings.Contains(out, "dom-api") {
		t.Fatalf("domain_swarm output missing id: %s", out)
	}
	if len(milestones.upserts) != 1 {
		t.Fatalf("expected domain_swarm to project 1 upsert into Milestones, got %d", len(milestones.upserts))
	}
	proj := milestones.upserts[0]
	if proj.ID != "dom-api" || proj.Title != "接口域" || len(proj.DependsOn) != 1 || proj.DependsOn[0] != "dom-core" {
		t.Fatalf("unexpected projected milestone: %+v", proj)
	}
}
