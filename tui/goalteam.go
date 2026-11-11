package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/RedHuang-0622/seelex/contract/dto"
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
	panelTeam      = "team"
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
	if key != "alt+g" && key != "alt+t" && key != "alt+s" {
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
		model.uiError = "先处理当前待批选择，再打开目标/团队/子代理面板"
		return true, model, nil
	}
	if (key == "alt+g" && model.panel == panelGoal) || (key == "alt+t" && model.panel == panelTeam) ||
		(key == "alt+s" && model.panel == panelSubagents) {
		model.panel = panelNone
		return true, model, nil
	}
	model.uiError = ""
	switch key {
	case "alt+g":
		model.panel = panelGoal
		return true, model, nil
	case "alt+s":
		// 子代理面板是**驱动读面**：打开就排一次拉取 + 一条刷新节拍（IO 在 Cmd 里）。
		updated, command := model.openSubagents()
		return true, updated, command
	}
	// Alt+T：打开团队看板。J-1a 之后面板内容全在会话快照里（Runtime.TeamworkBoard），
	// 因此不再排异步命令——IO 不在 Update 里，也不需要"重新取一次"这个动作。
	model.panel = panelTeam
	return true, model, nil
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
	case panelTeam:
		return model.teamPanelLines()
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

// teamPanelLines 渲染团队看板（数据源 = Snapshot.Runtime.TeamworkBoard，与 GUI
// 「团队看板」子页**同源投影**）。
//
// 2026-10-12（J-1a）：这一段原本上半部分渲染 Agent Team 只读面（成员表 / 发言顺序 /
// 定时 agent / 发言调度运行态），随 Agent Team 用户面退场整段删除。剩下的是团队看板
// （teamwork，保留面）——它本来就是"leader 的硬编排面"，与已退场的"发言调度面"是
// 两件东西（旧面板把它们上下摆在一起，反而容易读成一份名册）。
//
// 无计划（没有里程碑也没有工作项）时给一条明确的自述，不留空壳：用户按了 Alt+T 就
// 该看见"这里为什么是空的"。
func (model Model) teamPanelLines() []string {
	lines := model.teamBoardLines()
	if len(lines) == 0 {
		lines = []string{StyleMuted.Render("  ◆ 团队看板  当前会话没有团队计划（team_plan 还没排过活）")}
	}
	// 工具记录（当前视图会话的会话级读数，与 GUI「状态 → 工具记录」同源）：没开计数或没记过时
	// 整块不出现——不追加空壳（toolRecordLines 返回 nil）。
	lines = append(lines, model.toolRecordLines()...)
	lines = append(lines, StyleMuted.Render("  ·  Alt+T 关闭 · Alt+G 看目标 · Esc 关闭"))
	return clampLines(lines, panelLineLimit)
}

// teamBoardLines 渲染**团队看板**（数据源 = Snapshot.Runtime.TeamworkBoard，与 GUI
// 「团队看板」子页**同源投影**：同一份后端只读投影，不另起一套取值）。
// 无计划（nil 或没有里程碑也没有工作项）→ nil：不追加空壳，口径同 GUI。
//
// 这一节刻意**不重算**状态与拓扑层号——那些是纯渲染件
// （gui/frontend/dist/team-board-view.js）的职责，终端里再折一遍就是第二份事实。
// 这里只把投影里已有的东西逐行说清楚：里程碑（屏障 + 内容）、里程碑下的工作项、
// teammate 队列。**没有阶段**：阶段口径已整条退场（2026-10-04），终端与 GUI 一样
// 不认这个形状（前端删了、终端留着 = headless 与有前端的路径不一致）。
func (model Model) teamBoardLines() []string {
	board := model.snapshot.Runtime.TeamworkBoard
	if board == nil || (len(board.Milestones) == 0 && len(board.WorkItems) == 0) {
		return nil
	}
	width := model.textLimit()
	running, done, failed := 0, 0, 0
	for _, job := range board.Jobs {
		// 作业状态那一格的词只有一份（契约 dto.AsyncState；板上的 State 是作业面
		// 折过来的同一份词面）：这里不再写第二份字面量。
		state, ok := dto.ParseAsyncState(job.State)
		if !ok {
			continue
		}
		switch state {
		case dto.AsyncStateRunning:
			running++
		case dto.AsyncStateDone:
			done++
		case dto.AsyncStateFailed, dto.AsyncStateKilled:
			failed++
		}
	}
	header := fmt.Sprintf("  ◆ 团队看板  %s · v%d · 里程碑 %d · 工作项 %d · %s · 作业 %d 跑/%d 完/%d 败",
		fallback(board.TeamID, "—"), board.Version, len(board.Milestones), len(board.WorkItems), rosterText(board),
		running, done, failed)
	lines := []string{StyleTaskRunning.Render(oneLine(header, width))}
	// 里程碑甘特：里程碑之间串行（屏障），里程碑内部是工作项依赖 DAG。终端里同样
	// **不重算**依赖层号与状态折算（那是渲染件的职责），只把投影里的东西逐行说清楚。
	for _, milestone := range board.Milestones {
		deps := "—"
		if len(milestone.DependsOn) > 0 {
			deps = strings.Join(milestone.DependsOn, ",")
		}
		line := fmt.Sprintf("  里程碑 %s %s  屏障:%s", milestone.ID, fallback(milestone.Status, "pending"), deps)
		if content := oneLine(milestone.Content, width/2); content != "" {
			line += " · " + content
		}
		lines = append(lines, StyleMuted.Render(oneLine(line, width)))
		for _, item := range board.WorkItems {
			if item.Milestone != milestone.ID {
				continue
			}
			detail := fmt.Sprintf("    %s %s · %s · %s", item.ID, item.Name, fallback(item.Status, "pending"), fallback(item.Role, "—"))
			if item.Interrupted {
				detail += " · 可重派"
			}
			if len(item.DependsOn) > 0 {
				detail += " · deps:" + strings.Join(item.DependsOn, ",")
			}
			lines = append(lines, StyleMuted.Render(oneLine(detail, width)))
			// 作业行跟着工作项走（归属只有一个形状：job.Node = 工作项 id）——原来挂在
			// 阶段下面，阶段退了就挂到甘特节点下面。
			for _, job := range board.Jobs {
				if job.Node != item.ID {
					continue
				}
				lines = append(lines, StyleMuted.Render(oneLine(
					fmt.Sprintf("      作业 %s %s %s", job.Handle, fallback(job.State, "—"), formatByteSize(job.Bytes)), width)))
			}
		}
	}
	// teammate 段：名字 / 状态 / 负责的工作项名称队列（看板要回答"这个人手上还有什么"）。
	for _, member := range board.Members {
		if !rosterMember(member) {
			continue
		}
		queue := "空"
		if len(member.Queue) > 0 {
			queue = strings.Join(member.Queue, " → ")
		}
		lines = append(lines, StyleMuted.Render(oneLine(
			fmt.Sprintf("  %s %s  队列:%s", member.Role, fallback(member.Status, "free"), queue), width)))
	}
	if board.Recovered {
		// 来自会话存档快照（活体投影给不出时才兜底）：与 GUI 同形的痕迹标记。
		lines = append(lines, StyleMuted.Render("  ·  自快照恢复（活体投影给不出，这份看板来自会话存档）"))
	}
	if board.Stale {
		lines = append(lines, StyleMuted.Render("  ·  句柄投影可能过期（jobs I-4：句柄只在内存，进程重启后作废）"))
	}
	return lines
}

// rosterMember 是"这位成员要不要逐行列出"的唯一判据：名下有未完成的队列，
// 或状态位有值。团队看板（teamBoardLines）与侧栏队友节（sidebarTeamSection）
// 共用这一份口径——同一判据在第二处出现即视为缺陷。
func rosterMember(member dto.TeamworkMemberView) bool {
	return len(member.Queue) > 0 || member.Status != ""
}

// rosterText 是在编一行：有产品级上限时写「在编 n/max」（看板要能区分"正常"与"顶到上限"），
// 没有上限时只写「在编 n」——不编造一个不存在的上限。
//
// 成员**不在这里逐行列出**：成员表归 Alt+T 面板上半段的 AgentTeam 那一节。同一块面板里
// 再列一遍"在编"，只会让人以为有两份互相矛盾的名册（AgentTeam 是发言调度面，
// 团队看板是 leader 的硬编排面，两者本来就可能是不同的集合）。
func rosterText(board *dto.TeamworkBoardView) string {
	if board.MaxMembers > 0 {
		return fmt.Sprintf("在编 %d/%d", len(board.Members), board.MaxMembers)
	}
	return fmt.Sprintf("在编 %d", len(board.Members))
}

// formatByteSize 把字节数压成终端友好的短形态（0 → "0B"，不写"0.0KiB"）。
func formatByteSize(bytes int64) string {
	switch {
	case bytes <= 0:
		return "0B"
	case bytes < 1024:
		return fmt.Sprintf("%dB", bytes)
	case bytes < 1024*1024:
		return fmt.Sprintf("%.1fKiB", float64(bytes)/1024)
	default:
		return fmt.Sprintf("%.1fMiB", float64(bytes)/(1024*1024))
	}
}

// memberLine 已随 Agent Team 只读面退场（2026-10-12 J-1a）删除：它渲染成员表的
// 一行（位置/角色/kind/tools_policy/角色会话尾号），成员表没有读面了。
//
// 员工在团队看板里的那一行由 teamBoardLines 自己给（成员名 / 状态 / 队列）：看板要
// 回答的是"这个人手上还有什么"，与"他在发言顺序里排第几"不是同一件事。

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
	case dto.TeamworkItemFailed: // = hub.SubsessionStateFailed（同词）
		return attentionNeedsAttention
	case dto.TeamworkItemRunning: // = hub.SubsessionStateRunning（同词）
		return attentionRunning
	case dto.TeamworkItemDone, dto.TeamworkItemReview: // dto done = hub.SubsessionStateDone（同词）
		return attentionDone
	default:
		return attentionIdle
	}
}

// attentionGatePrefix 判断一个卡点是否属于"要人动手"的类别。
//
// 卡点词表唯一判据在 backend/multiagent/teamwork（ItemGate，`<前缀>:<中文>`）：
// 这里的**前缀**消费同那一处词表的类别段——review（等你裁决）/ merge
// （改动未合并待处置）/ failed（待人工处置）需要 leader 动手，其余
// （done / job / gate / ready）是等待或无需动作。用前缀而不是整句匹配，
// 中文措辞变化不会漂移这个判据。
func attentionGatePrefix(gate string) bool {
	prefix := gate
	if idx := strings.Index(gate, ":"); idx >= 0 {
		prefix = gate[:idx]
	}
	switch prefix {
	case "review", "merge", "failed":
		return true
	default:
		return false
	}
}

// itemAttentionTier 把一个工作项折成注意力层：中断（状态说在跑、句柄已作废，
// 可重派）与"要人动手"的卡点直接提请注意，其余按状态词折算。
func itemAttentionTier(item dto.TeamworkWorkItemView) attentionTier {
	if item.Interrupted || attentionGatePrefix(item.Gate) {
		return attentionNeedsAttention
	}
	return attentionTierOf(item.Status)
}

// teammateAttentionTier 把一位在编 teammate 折成注意力层：取它自身状态与名下
// 工作项里的最高层。归属判据与后端看板投影同一条（backend/multiagent/teamwork
// 的 board_view：item.Role 与 member.Role 严格相等，emp_<role> 不做模糊匹配）。
func teammateAttentionTier(member dto.TeamworkMemberView, items []dto.TeamworkWorkItemView) attentionTier {
	tier := attentionTierOf(member.Status)
	for _, item := range items {
		if item.Role == member.Role {
			if owned := itemAttentionTier(item); owned > tier {
				tier = owned
			}
		}
	}
	return tier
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
