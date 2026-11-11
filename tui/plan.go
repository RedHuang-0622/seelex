package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// ── Plan 面板图标 ────────────────────────────────────────────

var planNodeIcons = map[protocol.NodeStatus]string{
	protocol.NodePending:   "○",
	protocol.NodeQueued:    "◌",
	protocol.NodeRunning:   "▶",
	protocol.NodeCompleted: "✓",
	protocol.NodeFailed:    "✗",
	protocol.NodeAborted:   "⊘",
	protocol.NodeSkipped:   "–",
	protocol.NodeCanceled:  "⊘",
	protocol.NodePanicked:  "⚠",
}

var planNodeColors = map[protocol.NodeStatus]lipgloss.Color{
	protocol.NodePending:   lipgloss.Color("240"), // 灰
	protocol.NodeQueued:    lipgloss.Color("69"),  // 蓝
	protocol.NodeRunning:   lipgloss.Color("220"), // 金
	protocol.NodeCompleted: lipgloss.Color("76"),  // 绿
	protocol.NodeFailed:    lipgloss.Color("196"), // 红
	protocol.NodeAborted:   lipgloss.Color("124"), // 暗红
	protocol.NodeSkipped:   lipgloss.Color("242"), // 浅灰
	protocol.NodeCanceled:  lipgloss.Color("124"), // 暗红
	protocol.NodePanicked:  lipgloss.Color("201"), // 紫红
}

var planStatusIcons = map[protocol.PlanStatus]string{
	protocol.PlanPending:   "○",
	protocol.PlanRunning:   "◉",
	protocol.PlanCompleted: "●",
	protocol.PlanFailed:    "●",
	protocol.PlanAborted:   "●",
}

func planNodeIcon(status protocol.NodeStatus) string {
	if icon, ok := planNodeIcons[status]; ok {
		return icon
	}
	return "?"
}

func planNodeColor(status protocol.NodeStatus) lipgloss.Color {
	if c, ok := planNodeColors[status]; ok {
		return c
	}
	return lipgloss.Color("240")
}

func planStatusIcon(status protocol.PlanStatus) string {
	if icon, ok := planStatusIcons[status]; ok {
		return icon
	}
	return "○"
}

// planModeLabel 区分 tasklist 门禁与 plan_run 执行：PlanRunning 时是 plan 模式
// （节点打勾来自执行事件投影），其余状态是 tasklist 模式（节点打勾来自
// task_check_node 在途打点）。
func planModeLabel(plan *protocol.PlanState) string {
	if plan.Status == protocol.PlanRunning {
		return "Plan"
	}
	return "Tasklist"
}

// progressBar 渲染一个水平进度条 [████░░░░]。
func progressBar(fraction float64, width int) string {
	if width < 2 {
		width = 2
	}
	filled := int(fraction * float64(width))
	if filled > width {
		filled = width
	}
	if fraction > 0 && filled == 0 {
		filled = 1
	}
	return "[" + strings.Repeat("█", filled) + strings.Repeat("░", width-filled) + "]"
}

// PlanPanel 根据 effort 渲染 Plan 面板。无活跃 Plan 时返回空字符串。
func PlanPanel(plan *protocol.PlanState, effort string, termWidth int) string {
	if plan == nil {
		return ""
	}
	switch effort {
	case "lite":
		return renderPlanLite(plan, termWidth)
	case "medium":
		return renderPlanMedium(plan, termWidth)
	case "high":
		return renderPlanHigh(plan, termWidth)
	case "max":
		return renderPlanMax(plan, termWidth)
	default:
		return renderPlanMedium(plan, termWidth)
	}
}

// PlanPanelHeight 返回 plan 面板占用的行数（用于 convHeight 计算）。
func PlanPanelHeight(plan *protocol.PlanState, effort string) int {
	if plan == nil {
		return 0
	}
	switch effort {
	case "lite":
		return 1
	case "medium":
		h := 3 + len(plan.Nodes)
		if h > 18 {
			h = 18
		}
		return h
	case "high":
		h := 2 + len(plan.Nodes) + 1
		if h > 30 {
			h = 30
		}
		return h
	case "max":
		// max 的固定行（顶边框/统计/分隔/表头/底边框）至少 5 行：预算必须容纳
		// 渲染的固定部分，否则"渲染 ≤ 预算"这条硬约束在空计划上不可满足。
		h := 2 + len(plan.Nodes) + 1
		if h > 30 {
			h = 30
		}
		if h < 5 {
			h = 5
		}
		return h
	default:
		return 0
	}
}

// ── Lite ─────────────────────────────────────────────────────
// 单行：◉ plan: step-name  [████░░░░  40%]  5.2s
func renderPlanLite(p *protocol.PlanState, _ int) string {
	var running string
	for _, n := range p.Nodes {
		if n.Status == protocol.NodeRunning {
			running = n.Label
			break
		}
	}
	if running == "" && len(p.Nodes) > 0 {
		running = p.Nodes[0].Label
	}
	icon := planStatusIcon(p.Status)
	bar := progressBar(p.Progress, 12)
	pct := int(p.Progress * 100)
	elapsed := p.Elapsed
	if elapsed == "" {
		elapsed = "—"
	}
	style := lipgloss.NewStyle().Foreground(lipgloss.Color("250"))
	return style.Render(fmt.Sprintf(" %s plan: %s  %s  %d%%  %s", icon, running, bar, pct, elapsed))
}

// ── Medium ───────────────────────────────────────────────────
// 标题 + 节点列表（紧凑打点表）
func renderPlanMedium(p *protocol.PlanState, width int) string {
	done := completedCount(p.Nodes)
	total := len(p.Nodes)
	var b strings.Builder

	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("250"))
	icon := planStatusIcon(p.Status)
	b.WriteString(titleStyle.Render(fmt.Sprintf(" %s %s: %s (%d/%d)", icon, planModeLabel(p), p.Name, done, total)))
	if p.Elapsed != "" {
		b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("242")).Render("  " + p.Elapsed))
	}
	b.WriteString("\n")

	sepWidth := min(width-2, 60)
	sep := lipgloss.NewStyle().Foreground(lipgloss.Color("237"))
	b.WriteString(sep.Render(" " + strings.Repeat("─", sepWidth)))
	b.WriteString("\n")

	for _, n := range p.Nodes {
		icon := planNodeIcon(n.Status)
		color := planNodeColor(n.Status)
		elapsed := n.Elapsed
		if elapsed == "" {
			elapsed = "—"
		}
		nodeStyle := lipgloss.NewStyle().Foreground(color)
		b.WriteString(fmt.Sprintf("  %s %s  %s\n",
			nodeStyle.Render(icon),
			nodeStyle.Render(n.Label),
			lipgloss.NewStyle().Foreground(lipgloss.Color("242")).Render(elapsed)))
	}

	bar := progressBar(p.Progress, min(sepWidth, 40))
	b.WriteString(sep.Render(" " + bar))
	return b.String()
}

// ── High / Max 共用的树展开与预算折叠 ────────────────────────
//
// P2 修复：渲染行数受 PlanPanelHeight 的预算硬约束。此前 renderPlanHigh /
// renderPlanMax 全量遍历节点、Children 行完全不计入预算，带 Children 的
// 多节点计划把帧底（输入框 + 快捷栏）冲出屏幕。现在节点树先展开成行清单，
// 超出预算的行折叠成"另有 N 条"（宁少勿溢，对齐 sidebar 的列表截断模式）。

// planLine 是节点树展开后的一个渲染行：节点与其 Children 各占一行，
// 缩进层级由 depth 表达，是否 Children 行决定竖线/深缩进的画法。
type planLine struct {
	depth   int
	child   bool
	label   string
	status  protocol.NodeStatus
	elapsed string
}

// planRenderLines 把整棵节点树展开成渲染行清单（节点行 + Children 行各一行）。
// high / max 两个渲染器消费同一份清单——行数判据只有一处，不会各算各的。
func planRenderLines(p *protocol.PlanState) []planLine {
	var lines []planLine
	for i := range p.Nodes {
		n := &p.Nodes[i]
		lines = append(lines, planLine{
			depth: n.Depth, label: n.Label, status: n.Status, elapsed: n.Elapsed,
		})
		for _, child := range n.Children {
			lines = append(lines, planLine{
				depth: n.Depth, child: true,
				label: child.Label, status: child.Status, elapsed: child.Elapsed,
			})
		}
	}
	return lines
}

// planFoldLines 按节点行预算折叠行清单：可见行 + 被折叠数。budget 是扣除
// 固定行后的节点行额度；行清单超预算时，提示行占掉额度的最后一行
// （不截断时提示行不出现，预算内的行完整可见）。负预算按 0 处理。
func planFoldLines(lines []planLine, budget int) (visible []planLine, hidden int) {
	if budget < 0 {
		budget = 0
	}
	if len(lines) <= budget {
		return lines, 0
	}
	if budget == 0 {
		return nil, len(lines)
	}
	return lines[:budget-1], len(lines) - (budget - 1)
}

// planElapsedOf 归一化节点耗时显示（空 = "—"），high/max 两行渲染器共用。
func planElapsedOf(line planLine) string {
	if line.elapsed == "" {
		return "—"
	}
	return line.elapsed
}

// ── High ─────────────────────────────────────────────────────
// 带缩进的节点树 + 状态列；行数受预算硬约束，label 超宽按主列宽截断。
func renderPlanHigh(p *protocol.PlanState, width int) string {
	done := completedCount(p.Nodes)
	total := len(p.Nodes)
	var b strings.Builder

	// 节点行预算 = 面板预算 - 固定行（标题/分隔/进度条）；行清单超预算时
	// 提示行占掉额度的最后一行（见 planFoldLines）。
	lines, hidden := planFoldLines(planRenderLines(p), PlanPanelHeight(p, "high")-3)

	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("250"))
	icon := planStatusIcon(p.Status)
	b.WriteString(titleStyle.Render(fmt.Sprintf(" %s %s: %s (%d/%d)", icon, planModeLabel(p), p.Name, done, total)))
	if p.Elapsed != "" {
		b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("242")).Render("  " + p.Elapsed))
	}
	b.WriteString("\n")

	sepWidth := min(width-2, 70)
	sep := lipgloss.NewStyle().Foreground(lipgloss.Color("237"))
	b.WriteString(sep.Render(" " + strings.Repeat("─", sepWidth)))
	b.WriteString("\n")

	for _, line := range lines {
		b.WriteString(renderPlanHighLine(line, width))
	}
	if hidden > 0 {
		b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("242")).
			Render("  " + truncatedListHint(hidden)))
		b.WriteString("\n")
	}

	bar := progressBar(p.Progress, min(sepWidth, 40))
	b.WriteString(sep.Render(" " + bar))
	return b.String()
}

// renderPlanHighLine 渲染 high 密度的一行：缩进 + 图标 + label + 耗时。
// label 超出主列剩余宽度时截断（truncateWidth 显示宽感知，宽字符安全）。
func renderPlanHighLine(line planLine, width int) string {
	indent := strings.Repeat("  ", line.depth)
	if line.child {
		indent += "  │  "
	}
	elapsed := planElapsedOf(line)
	nodeStyle := lipgloss.NewStyle().Foreground(planNodeColor(line.status))
	prefix := "  " + indent + nodeStyle.Render(planNodeIcon(line.status)) + " "
	suffix := "  " + lipgloss.NewStyle().Foreground(lipgloss.Color("242")).Render(elapsed)
	limit := width - lipgloss.Width(prefix) - lipgloss.Width(suffix)
	return prefix + nodeStyle.Render(truncateWidth(line.label, limit)) + suffix + "\n"
}

// ── Max ──────────────────────────────────────────────────────
// 全宽表格风格，带边框、token、重试统计；行数受预算硬约束（同 high）。
func renderPlanMax(p *protocol.PlanState, width int) string {
	done := completedCount(p.Nodes)
	total := len(p.Nodes)
	var b strings.Builder

	border := lipgloss.NewStyle().Foreground(lipgloss.Color("237"))
	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("250"))

	// 节点行预算 = 面板预算 - 固定行（顶边框/统计/分隔/表头/底边框）。
	lines, hidden := planFoldLines(planRenderLines(p), PlanPanelHeight(p, "max")-5)

	b.WriteString(border.Render(fmt.Sprintf(" ╔═ %s %s: %s ═══════════════════════════╗",
		planStatusIcon(p.Status), planModeLabel(p), p.Name)))
	b.WriteString("\n")
	b.WriteString(titleStyle.Render(fmt.Sprintf(" ║  %d/%d nodes completed", done, total)))
	if p.Elapsed != "" {
		b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("242")).
			Render(fmt.Sprintf("  ─  %s", p.Elapsed)))
	}
	b.WriteString("\n")

	b.WriteString(border.Render(fmt.Sprintf(" ╟─ %s ──────────────────────────────────╢",
		strings.Repeat("─", min(50, width-30)))))
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf(" ║  %-24s %-7s %-8s║\n", "Step", "Status", "Time"))

	for _, line := range lines {
		b.WriteString(renderPlanMaxLine(line))
	}
	if hidden > 0 {
		b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("242")).
			Render(" ║  " + truncatedListHint(hidden)))
		b.WriteString("\n")
	}

	b.WriteString(border.Render(fmt.Sprintf(" ╚═%s╝", strings.Repeat("═", min(55, width-10)))))
	return b.String()
}

// renderPlanMaxLine 渲染 max 表格的一行；label 列固定宽 20 / 16（子行），
// 超宽截断保证行宽不随 label 内容失控。
func renderPlanMaxLine(line planLine) string {
	indent := strings.Repeat(" ", line.depth*2)
	if line.child {
		indent += "    "
	}
	elapsed := planElapsedOf(line)
	nodeStyle := lipgloss.NewStyle().Foreground(planNodeColor(line.status))
	status := styleStatusText(line.status).Render(line.status.String())
	if line.child {
		return fmt.Sprintf(" ║  %s│  %s %-16s %-7s %-8s║\n",
			indent,
			nodeStyle.Render(planNodeIcon(line.status)),
			nodeStyle.Render(truncateWidth(line.label, 16)),
			status, elapsed)
	}
	return fmt.Sprintf(" ║  %s%s %-20s %-7s %-8s║\n",
		indent,
		nodeStyle.Render(planNodeIcon(line.status)),
		nodeStyle.Render(truncateWidth(line.label, 20)),
		status, elapsed)
}

// styleStatusText 给节点状态上色（参数是**契约枚举**：读状态词的地方只许引常量，
// 不许再写一份字面量）。
func styleStatusText(status protocol.NodeStatus) lipgloss.Style {
	switch status {
	case protocol.NodeRunning, protocol.NodeWorktreeCreating, protocol.NodeRebasing, protocol.NodeMerging:
		return lipgloss.NewStyle().Foreground(lipgloss.Color("220"))
	case protocol.NodeCompleted, protocol.NodeSkipped:
		return lipgloss.NewStyle().Foreground(lipgloss.Color("76"))
	case protocol.NodeFailed:
		return lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
	case protocol.NodePanicked:
		return lipgloss.NewStyle().Foreground(lipgloss.Color("201"))
	case protocol.NodeCanceled, protocol.NodeAborted:
		return lipgloss.NewStyle().Foreground(lipgloss.Color("124"))
	default:
		return lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	}
}

func completedCount(nodes []protocol.PlanNode) int {
	n := 0
	for _, node := range nodes {
		if node.Status == protocol.NodeCompleted || node.Status == protocol.NodeSkipped {
			n++
		}
	}
	return n
}
