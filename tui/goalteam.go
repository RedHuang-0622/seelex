package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// goalteam.go — 目标治理与 AgentTeam 的 TUI 只读面（Alt+G / Alt+T）。
//
// 口径（tui/README.md 的边界）：
//   - 面板是**纯投影**：目标面板只读 Snapshot.Runtime.GoalGovernance（application
//     已经在状态迁移后投好影），团队面板走一次 tea.Cmd 异步读
//     AppController 的可选团队读面（*protocol.Service.AgentTeamView，与 GUI 经
//     Bridge 读的是同一个面）；
//   - 面板**只读**：不提交输入、不改后端状态、不新增只对终端生效的业务事实；
//   - 面板高度由 panelLines() 一处给出，View 渲染的行数必须与它一致（测试钉住），
//     否则 convHeight 会把 viewport 撑破。

const (
	panelNone      = ""
	panelGoal      = "goal"
	panelSubagents = "subagents"
)

// 面板的展示上限：裁决正文按 rune 截断，行数上限防止长团队把对话区挤没。
const (
	panelLineLimit       = 12
	panelTextLimit       = 96
	goalHistoryLineLimit = 4
)

// errTeamViewUnsupported / teamViewReader / teamViewMsg / fetchTeamView /
// applyTeamView 已随 Agent Team 只读面退场（2026-10-12 J-1a）整段删除：Alt+T 面板
// 上半段读的是 `*protocol.Service.AgentTeamView`（成员表 + 发言调度运行态），
// 那个读面随 Agent Team 用户面退场，因此这一段没有读面可等。
//
// 面板本身**保留**：它下半段的团队看板（数据源 = Snapshot.Runtime.TeamworkBoard）
// 是保留下来的能力面（teamwork），而且它现在成了面板的唯一内容——不再需要异步取数。

// handlePanelKey 处理只读面板的按键：Alt+G 目标治理、Alt+T 团队看板、Alt+S 子代理、
// Esc 关闭；子代理面板打开时 ↑↓ 移动选中行。
// handled=false 表示该键不属于面板面（调用方按常规继续处理）。
//
// 与审批面板的互斥：有待批选择时不打开只读面板——两种面板同屏会让人分不清当前
// 该按什么键（选择面板的数字键/回车才是那一步的出口）。
func (model Model) handlePanelKey(message tea.KeyMsg) (bool, tea.Model, tea.Cmd) {
	key := message.String()
	if key != "alt+g" && key != "alt+s" {
		if key == "esc" && model.panel != panelNone {
			model.panel = panelNone
			return true, model, nil
		}
		// 子代理面板开着时 ↑↓ 归它（列表选择），不落到输入框历史里。
		if (key == "up" || key == "down") && model.panel == panelSubagents {
			delta := 1
			if key == "up" {
				delta = -1
			}
			return true, model.moveSubagentSelection(delta), nil
		}
		return false, model, nil
	}
	if model.snapshot.Interaction != nil {
		model.uiError = "先处理当前待批选择，再打开目标/子代理面板"
		return true, model, nil
	}
	if (key == "alt+g" && model.panel == panelGoal) ||
		(key == "alt+s" && model.panel == panelSubagents) {
		model.panel = panelNone
		return true, model, nil
	}
	model.uiError = ""
	switch key {
	case "alt+g":
		model.panel = panelGoal
		return true, model, nil
	default:
		// 子代理面板是**驱动读面**：打开就排一次拉取 + 一条刷新节拍（IO 在 Cmd 里）。
		updated, command := model.openSubagents()
		return true, updated, command
	}
}

// panelHeight 是面板占用的行数（0 = 未打开）；convHeight 用它扣减对话区高度。
func (model Model) panelHeight() int {
	return len(model.panelLines())
}

// renderPanel 渲染面板正文（空串 = 未打开）。
func (model Model) renderPanel() string {
	return strings.Join(model.panelLines(), "\n")
}

// panelLines 是面板的唯一渲染源：高度与正文都由它给出，两者不可能不一致。
func (model Model) panelLines() []string {
	switch model.panel {
	case panelGoal:
		return model.goalPanelLines()
	case panelSubagents:
		return model.subagentPanelLines()
	default:
		return nil
	}
}

// goalPanelLines 渲染目标治理只读面（数据源 = Snapshot.Runtime.GoalGovernance，
// 与 GUI 「目标」面板同源投影；未上线 goal 时给出上线入口提示）。
//
// 面板的可见性口径与 GUI 一致：**归 goal 状态机**——栈上没有 active 帧（收口/归档）
// 就只给上线提示，不留空壳。收口账本（History）跟着看板一起出现：它是"已结束的
// 目标"那一节，与活动栈正交，但不单独撑起一块面板。
func (model Model) goalPanelLines() []string {
	goal := model.snapshot.Runtime.GoalGovernance
	if goal == nil || !goal.Active {
		lines := []string{StyleMuted.Render("  ◆ GOAL  当前会话没有活跃 goal（#goal 或 goal_begin 上线）")}
		if model.snapshot.Runtime.GoalSkillActive {
			lines = append(lines, StyleMuted.Render("  ·  goal skill 已激活，等待 goal_begin"))
		}
		lines = append(lines, StyleMuted.Render("  ·  Esc 关闭"))
		return lines
	}
	header := fmt.Sprintf("  ◆ GOAL  %s · %s",
		fallback(goal.Status.String(), "active"), fallback(goal.GoalID, "—"))
	if goal.Recovered {
		// 这一帧来自会话存档快照（活体栈给不出时才兜底）：是个**痕迹**，不是结论——
		// 活体一恢复，后端下次投影自然撤掉它。
		header += " · 自快照恢复"
	}
	lines := []string{StyleTaskRunning.Render(header)}
	if title := oneLine(goal.Title, model.textLimit()); title != "" {
		lines = append(lines, StyleChoiceInactive.Render("  "+title))
	}
	lines = append(lines, model.goalHistoryLines()...)
	lines = append(lines, StyleMuted.Render("  ·  Alt+T 看团队 · Esc 关闭"))
	return lines
}

// goalHistoryLines 渲染「历史目标」一节：本会话已收口/中止目标的只读账本。
//
// 它是**另一件东西**，不是看板的一部分：看板主体写的是"当前治理中的那一帧"，
// 账本写的是"已经结束的目标"（口径见 docs/arch/session-board-metadata-lifecycle.md
// §3.1）。混在一行里就是把 finished 的目标读成当前目标。
//
// 只显示最近 goalHistoryLineLimit 条（终端面板会挤掉对话区），多出的折叠成一行——
// 折叠数字只说"还有几条"，不重排、不摘要。
func (model Model) goalHistoryLines() []string {
	goal := model.snapshot.Runtime.GoalGovernance
	if goal == nil || len(goal.History) == 0 {
		return nil
	}
	width := model.textLimit()
	entries := goal.History
	hidden := 0
	if len(entries) > goalHistoryLineLimit {
		hidden = len(entries) - goalHistoryLineLimit
		entries = entries[len(entries)-goalHistoryLineLimit:]
	}
	lines := []string{StyleMuted.Render(fmt.Sprintf("  ·  历史目标 %d", len(goal.History)))}
	for _, entry := range entries {
		parts := []string{fallback(strings.ToUpper(strings.TrimSpace(entry.Status)), "—")}
		if reason := oneLine(entry.ClosedReason, width/3); reason != "" {
			parts = append(parts, reason)
		}
		if entry.ProgressCount > 0 {
			parts = append(parts, fmt.Sprintf("打点 %d 条", entry.ProgressCount))
		}
		if at := formatGoalClosedAt(entry.ClosedAt); at != "" {
			parts = append(parts, "收口 "+at)
		}
		lines = append(lines, StyleMuted.Render(oneLine(fmt.Sprintf("     %s %s · %s",
			fallback(entry.GoalID, "—"), oneLine(entry.Title, width/2), strings.Join(parts, " · ")), width)))
	}
	if hidden > 0 {
		lines = append(lines, StyleMuted.Render(fmt.Sprintf("     ·  另有 %d 条更早的收口已折叠", hidden)))
	}
	return lines
}

// formatGoalClosedAt 把存档里的 unix 秒压成 "YYYY-MM-DD HH:MM"（0/负数 → ""，
// 不把渲染层的猜测当成事实：面板只报它有的东西）。
func formatGoalClosedAt(at int64) string {
	if at <= 0 {
		return ""
	}
	return time.Unix(at, 0).Format("2006-01-02 15:04")
}

// clampLines 截断超长面板：多出的内容折叠成一行提示，避免挤掉对话区。
func clampLines(lines []string, limit int) []string {
	if limit <= 0 || len(lines) <= limit {
		return lines
	}
	clamped := append([]string(nil), lines[:limit-1]...)
	clamped = append(clamped, StyleMuted.Render(fmt.Sprintf("  ·  另有 %d 行已折叠（GUI 团队看板可看全）", len(lines)-limit+1)))
	return clamped
}

// textLimit 是面板正文按终端宽度换算的展示上限（中文按 1 rune 计，宽度安全余量 6）。
func (model Model) textLimit() int {
	width := model.width - 6
	if width < 20 {
		width = 20
	}
	if width > panelTextLimit {
		width = panelTextLimit
	}
	return width
}

// oneLine 把多行文本压成一行并按 rune 截断（面板是单行块的堆叠，不能有裸换行）。
func oneLine(text string, limit int) string {
	flat := strings.Join(strings.Fields(strings.ReplaceAll(text, "\n", " ")), " ")
	runes := []rune(flat)
	if limit <= 0 || len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "…"
}

// fallback 取非空值（面板上的空字段显示为占位符而不是空白）。
func fallback(value, placeholder string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return placeholder
	}
	return value
}

// shortID 已随 Agent Team 只读面退场（2026-10-12 J-1a）删除：它的唯一调用点是成员表
// 行的"角色会话 ID 尾号"（memberLine），成员表没有读面了。

// goalBadge 是状态行的 goal 短标记（与 GUI 的 GOAL badge 同口径：有活跃治理
// 或 skill 激活都显示 goal）。
func goalBadge(snapshot protocol.Snapshot) string {
	if goal := snapshot.Runtime.GoalGovernance; goal != nil && goal.Active {
		return "goal"
	}
	if snapshot.Runtime.GoalSkillActive {
		return "goal"
	}
	return ""
}

// ---------------------------------------------------------------------------
// 注意力分层（M5 侧栏三看板引入，Alt+T 团队看板同样消费）。
//
// 分层口径（docs/2026-11-11-tui-slimming/plan.md 的侧栏段）：🔔 提请注意 >
// ⟳ 运行中 > ✔ 已完成 > · 空闲。状态词表只有一份：工作项/定时任务用
// dto（pending/running/review/done/failed），子代理用 contract/hub
// （queued/running/done/failed）——两处词面天然重合，判据就写在同一处函数里，
// 渲染方（teamBoardLines、sidebarView）只按层取符号与提示，不再各自折算一遍。
// ---------------------------------------------------------------------------

// attentionTier 是注意力四层，值越大越要提请人注意（排序按数值比较）。
type attentionTier int

const (
	attentionIdle attentionTier = iota
	attentionDone
	attentionRunning
	attentionNeedsAttention
)

// attentionTierOf 把一条状态词折成注意力层。它消费的是**同一份词面**：
// dto.TeamworkItem*（工作项/定时任务）与 contracthub.SubsessionState*（子代理）
// 都落在 pending/running/review/done/failed/queued 这组词上，因此一张表够用；
// 两域同名词（failed/running/done）只保留一份常量引用——同一个词不写两次。
// 不认识的词按空闲画——渲染层不猜状态。
func attentionTierOf(status string) attentionTier {
	switch strings.TrimSpace(status) {
	case contracthub.SubsessionStateFailed:
		return attentionNeedsAttention
	case contracthub.SubsessionStateRunning:
		return attentionRunning
	case contracthub.SubsessionStateDone, "review":
		return attentionDone
	default:
		return attentionIdle
	}
}

// symbol 是该层的行首标记（🔔/⟳/✔/·）。
func (tier attentionTier) symbol() string {
	switch tier {
	case attentionNeedsAttention:
		return "🔔"
	case attentionRunning:
		return "⟳"
	case attentionDone:
		return "✔"
	default:
		return "·"
	}
}

// label 是该层的中文短语（提请注意/运行中/已完成/空闲）。
func (tier attentionTier) label() string {
	switch tier {
	case attentionNeedsAttention:
		return "提请注意"
	case attentionRunning:
		return "运行中"
	case attentionDone:
		return "已完成"
	default:
		return "空闲"
	}
}
