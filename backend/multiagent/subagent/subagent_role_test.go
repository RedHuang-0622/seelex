package session

import (
	"testing"

	"github.com/RedHuang-0622/seelex/backend/tool/fork"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// 角色名（Agent Profile id）必须从 fork 注册一路带到树投影：GUI 用 Role 当
// identicon seed，而"后台子代理列表"与"subagent 拓扑"各用一套 seed 会让同一条
// 子代理长成两张脸。Profile 就是角色名，落到节点的 Role（trim 后）。
func TestRegisterForkProjectsProfileAsNodeRole(t *testing.T) {
	tree := NewSubagentTree(nil)
	tree.RegisterFork("sess-main", dto.MainAgentNodeID, []fork.SubagentSpec{
		{ID: "node-code", Profile: "  code-reviewer  ", Goal: "review"},
		{ID: "node-plain", Goal: "no profile"},
	})

	nodes := map[string]dto.SubAgentTreeNode{}
	var walk func([]dto.SubAgentTreeNode)
	walk = func(items []dto.SubAgentTreeNode) {
		for _, item := range items {
			nodes[item.ID] = item
			walk(item.Children)
		}
	}
	walk(tree.Projection())

	code, ok := nodes["node-code"]
	if !ok {
		t.Fatalf("tree projection lost node-code: %+v", nodes)
	}
	if code.Role != "code-reviewer" {
		t.Fatalf("node-code role = %q, want 角色名 code-reviewer（trim 后）", code.Role)
	}
	plain, ok := nodes["node-plain"]
	if !ok {
		t.Fatalf("tree projection lost node-plain: %+v", nodes)
	}
	if plain.Role != "" {
		t.Fatalf("node-plain role = %q, want 空（没有 profile 就没有角色名）", plain.Role)
	}
}

// 跨进程派发路径不经 RegisterFork 时没有 spec.Profile 可言：调用方拿到 profile
// 后经 EnsureNodeRole 补齐。语义是"只补空值"——已登记的角色不被改写，补上才通知。
func TestEnsureNodeRoleFillsMissingRoleOnly(t *testing.T) {
	tree := NewSubagentTree(nil)
	tree.EnsureNode("sess-main", dto.MainAgentNodeID, "node-x", "goal", "")

	tree.EnsureNodeRole("node-x", "  backend-coding  ")
	if role := projectedRole(t, tree, "node-x"); role != "backend-coding" {
		t.Fatalf("role = %q, want backend-coding（EnsureNodeRole 补齐并 trim）", role)
	}

	tree.EnsureNodeRole("node-x", "other-profile")
	if role := projectedRole(t, tree, "node-x"); role != "backend-coding" {
		t.Fatalf("role = %q, want backend-coding（既有角色不被覆盖）", role)
	}

	tree.EnsureNodeRole("missing-node", "code-reviewer")
	if _, ok := projectedNode(tree, "missing-node"); ok {
		t.Fatal("EnsureNodeRole 不得凭空创建节点")
	}
}

func projectedNode(tree *SubagentTree, id string) (dto.SubAgentTreeNode, bool) {
	var found dto.SubAgentTreeNode
	ok := false
	var walk func([]dto.SubAgentTreeNode)
	walk = func(items []dto.SubAgentTreeNode) {
		for _, item := range items {
			if item.ID == id {
				found = item
				ok = true
			}
			walk(item.Children)
		}
	}
	walk(tree.Projection())
	return found, ok
}

func projectedRole(t *testing.T, tree *SubagentTree, id string) string {
	t.Helper()
	node, ok := projectedNode(tree, id)
	if !ok {
		t.Fatalf("tree projection lost node %s", id)
	}
	return node.Role
}
