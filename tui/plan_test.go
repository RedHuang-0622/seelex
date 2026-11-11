package tui

// plan_test.go —— Plan 面板渲染的预算硬约束判据（P2 修复）。
//
// 根因：renderPlanHigh / renderPlanMax 全量遍历节点并把 Children 行完全不计入
// PlanPanelHeight 的预算，带 Children 的多节点计划把帧底（输入框 + 快捷栏）
// 冲出屏幕。修复判据：渲染行数 ≤ 预算行数（超出行折叠为"另有 N 条"，
// 宁少勿溢，对齐 sidebar 的列表截断模式）。

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// planWithChildren 构造 top 个顶层节点、每个带 children 个子节点的计划
// （T1 的红测载荷：Children 行正是预算没算进去的那部分）。
func planWithChildren(top, children int) *protocol.PlanState {
	plan := &protocol.PlanState{
		Name:     "预算判据计划",
		Status:   protocol.PlanRunning,
		Progress: 0.4,
	}
	for i := 0; i < top; i++ {
		node := protocol.PlanNode{
			ID:     fmt.Sprintf("n%d", i),
			Label:  fmt.Sprintf("步骤 %d", i),
			Status: protocol.NodeRunning,
		}
		for j := 0; j < children; j++ {
			node.Children = append(node.Children, protocol.PlanNode{
				ID:     fmt.Sprintf("n%d-%d", i, j),
				Label:  fmt.Sprintf("子步骤 %d-%d", i, j),
				Status: protocol.NodePending,
			})
		}
		plan.Nodes = append(plan.Nodes, node)
	}
	return plan
}

// renderedLines 数一段面板输出占用的终端行数（以 \n 结尾的输出，\n 个数
// 就是行数；末行不带 \n 时补一行）。
func renderedLines(s string) int {
	if strings.HasSuffix(s, "\n") {
		return strings.Count(s, "\n")
	}
	return strings.Count(s, "\n") + 1
}

// TestRenderPlanHighRespectsHeightBudget T1：renderPlanHigh 对带 Children 的
// 多节点计划，渲染行数必须 ≤ PlanPanelHeight 的预算行数。
func TestRenderPlanHighRespectsHeightBudget(t *testing.T) {
	plan := planWithChildren(5, 5)
	budget := PlanPanelHeight(plan, "high")
	got := renderedLines(renderPlanHigh(plan, 80))
	if got > budget {
		t.Fatalf("renderPlanHigh 渲染 %d 行 > 预算 %d 行（Children 行未计入预算，冲掉帧底）", got, budget)
	}
}

// TestRenderPlanMaxRespectsHeightBudget T1 的 max 面板镜像：同样的预算硬约束。
func TestRenderPlanMaxRespectsHeightBudget(t *testing.T) {
	plan := planWithChildren(5, 5)
	budget := PlanPanelHeight(plan, "max")
	got := renderedLines(renderPlanMax(plan, 80))
	if got > budget {
		t.Fatalf("renderPlanMax 渲染 %d 行 > 预算 %d 行（Children 行未计入预算，冲掉帧底）", got, budget)
	}
}

// TestRenderPlanFoldsBeyondBudget 超多顶层节点同样受 cap 预算约束
// （len(Nodes) > 27 时预算被 cap 在 30，渲染不得全量展开）。
func TestRenderPlanFoldsBeyondBudget(t *testing.T) {
	plan := planWithChildren(40, 0)
	budget := PlanPanelHeight(plan, "high")
	got := renderedLines(renderPlanHigh(plan, 80))
	if got > budget {
		t.Fatalf("renderPlanHigh 渲染 %d 行 > 预算 %d 行（顶层节点未受 cap 预算约束）", got, budget)
	}
}

// TestRenderPlanKeepsSmallPlanUnfolded 无 Children、节点数在预算内的小计划
// 不得被误折叠（修复不许改变健康场景的可见性）。
func TestRenderPlanKeepsSmallPlanUnfolded(t *testing.T) {
	plan := planWithChildren(3, 0)
	got := renderPlanHigh(plan, 80)
	for i := 0; i < 3; i++ {
		if !strings.Contains(got, fmt.Sprintf("步骤 %d", i)) {
			t.Fatalf("预算内的小计划丢了节点 %d：\n%s", i, got)
		}
	}
	if strings.Contains(got, "另有") {
		t.Fatalf("预算内的小计划不该出现折叠提示：\n%s", got)
	}
}

// TestRenderPlanTruncatesOverwideLabel 节点 label 超宽按主列宽截断
// （横向溢出同样会破坏帧布局）。
func TestRenderPlanTruncatesOverwideLabel(t *testing.T) {
	plan := &protocol.PlanState{
		Name:   "超宽 label",
		Status: protocol.PlanRunning,
		Nodes: []protocol.PlanNode{{
			ID: "n0", Label: strings.Repeat("长", 200), Status: protocol.NodeRunning,
		}},
	}
	got := renderPlanHigh(plan, 80)
	if lipgloss.Width(got) > 80 {
		t.Fatalf("renderPlanHigh 输出宽度 %d > 主列宽 80（label 未截断）", lipgloss.Width(got))
	}
}
