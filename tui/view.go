package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/tui/splash"
)

const shortcutsBarH = 1

// awaitingApprovalStatus 是会话级待批状态的词（**引契约**，不写字面量：这一格只有
// 一份词表，TUI 只消费展示口径、不参与归属判定）。
const awaitingApprovalStatus = protocol.SessionStatusAwaitingApproval

func (model Model) convHeight() int {
	return max(model.height-model.topPanelH()-model.planPanelH()-model.panelHeight()-model.midPanelH()-model.bottomPanelH(), 4)
}
func (model Model) topPanelH() int {
	height := 2
	if len(model.pendingSessions()) > 0 {
		height++
	}
	return height
}
func (model Model) planPanelH() int {
	return PlanPanelHeight(model.snapshot.Runtime.Plan, model.snapshot.Runtime.Effort)
}
func (model Model) midPanelH() int {
	height := 0
	if model.suggMode && len(currentSuggestions(&model)) > 0 {
		height += suggWindowSize + 3
	}
	if model.snapshot.Chat.Running {
		height++ // ● receiving
	}
	if n := len(model.snapshot.Chat.InputQueue); n > 0 {
		height += 1 + min(n, queueVisibleCap) // queue: 标题 + 条目
		if n > queueVisibleCap {
			height++ // 截断提示行（与 renderQueue 的渲染行数同一口径）
		}
	}
	if model.uiError != "" {
		height++
	}
	return height
}
func (model Model) bottomPanelH() int { return model.textareaHeight + shortcutsBarH + 2 }

func (model Model) View() string {
	if !model.ready {
		return splash.Gradient + "\n\n  Loading...\n"
	}
	if model.showLogo {
		return splash.Render(model.width, model.height, model.snapshot.Runtime.Model)
	}
	// 双栏布局（M5）：主对话列照常整屏渲染，侧栏（三看板）在屏上时占掉右侧
	// sidebarWidth 列（主区各处宽度以 mainWidth() 为准）；不在屏上时主区占满。
	main := model.mainView()
	if sidebar := model.sidebarView(); sidebar != "" {
		return lipgloss.JoinHorizontal(lipgloss.Top, main, sidebar)
	}
	return main
}

func (model Model) mainView() string {
	var builder strings.Builder
	builder.WriteString(model.renderStatusBar())
	builder.WriteString("\n")
	if panel := model.renderPendingApprovals(); panel != "" {
		builder.WriteString(panel)
		builder.WriteString("\n")
	}
	if panel := PlanPanel(model.snapshot.Runtime.Plan, model.snapshot.Runtime.Effort, model.mainWidth()); panel != "" {
		builder.WriteString(panel)
		builder.WriteString("\n")
	}
	// 目标/团队只读面板（goalteam.go）：与 plan 面板同为对话区上方的上下文面板，
	// 高度已由 panelHeight() 从 convHeight 里扣掉。
	if panel := model.renderPanel(); panel != "" {
		builder.WriteString(panel)
		builder.WriteString("\n")
	}
	if model.snapshot.Interaction != nil {
		model.viewport.SetContent(model.renderInteraction())
	} else {
		model.viewport.SetContent(model.renderConversation())
	}
	builder.WriteString(model.viewport.View())
	builder.WriteString("\n")
	builder.WriteString(StyleSep.Render(strings.Repeat("─", model.mainWidth())))
	builder.WriteString("\n")
	if model.snapshot.Chat.Running {
		elapsed := time.Since(model.snapshot.Chat.StartedAt).Round(100 * time.Millisecond)
		builder.WriteString(StyleStatus.Render(fmt.Sprintf("  ● receiving  %s", elapsed)))
		builder.WriteString("\n")
	}
	builder.WriteString(model.renderQueue())
	if model.uiError != "" {
		builder.WriteString(StyleError.Render("  ✖ " + model.uiError))
		builder.WriteString("\n")
	}
	if model.suggMode {
		suggestions := currentSuggestions(&model)
		if len(suggestions) > 0 {
			builder.WriteString(renderSuggestions(suggestions, model.suggIdx, model.suggOffset, model.mainWidth(), model.textarea.Value()))
		}
	}
	builder.WriteString(StyleInputBox.Width(max(model.mainWidth()-2, 1)).Render(model.renderInputLine()))
	builder.WriteString("\n")
	builder.WriteString(model.renderShortcuts())
	return builder.String()
}

// pendingSessions 返回目录中处于 awaiting_approval 的会话行（跨会话待批
// 计数的目录面；Snapshot.Sessions 是后端目录联合镜像，非视图单格神谕）。
func (model Model) pendingSessions() []protocol.SessionInfo {
	if len(model.snapshot.Sessions) == 0 {
		return nil
	}
	var pending []protocol.SessionInfo
	for _, item := range model.snapshot.Sessions {
		// 下级会话不进 TUI 的会话行（B8-1/E11）：判据只有 sidebar.go 的
		// sessionRowVisible，目录是同一份 session.list 索引。
		if !sessionRowVisible(item.IsSubsession) {
			continue
		}
		if item.Status == awaitingApprovalStatus {
			pending = append(pending, item)
		}
	}
	return pending
}

// pendingApprovalCount 返回跨会话待批总数（状态行计数；单格审批仍只表达
// 当前视图会话的 Interaction，后台会话待批只计数、不做单格展开）。
func (model Model) pendingApprovalCount() int {
	total := 0
	for _, item := range model.pendingSessions() {
		if item.ApprovalCount > 0 {
			total += item.ApprovalCount
		} else {
			total++
		}
	}
	return total
}

// renderPendingApprovals 渲染待批会话的最小提示行：跨会话计数 + 短 ID。
// 这是 TUI 的最小承载面（无会话侧栏；不做平行会话管理）——切到目标会话后，
// 该会话的审批经既有单格 Interaction 呈现与 ResolveInteraction 处理。
func (model Model) renderPendingApprovals() string {
	pending := model.pendingSessions()
	if len(pending) == 0 {
		return ""
	}
	ids := make([]string, 0, len(pending))
	for _, item := range pending {
		id := item.ID
		if len(id) > 8 {
			id = id[len(id)-8:]
		}
		ids = append(ids, id)
	}
	total := model.pendingApprovalCount()
	label := StyleTaskRunning.Render(fmt.Sprintf("  ⚠ 待审批 %d 项", total))
	detail := StyleMuted.Render("  " + strings.Join(ids, " "))
	return label + detail
}

func (model Model) renderInputLine() string {
	// 使用 textarea.View() 而不是 Value()，这样光标跟随实际位置
	return FormatInput(model.textarea.View())
}

func (model Model) renderConversation() string {
	return renderConversation(model.snapshot.Conversation, model.mainWidth())
}

func effortBadge(effort string) string {
	colors := map[string]lipgloss.Color{
		"lite":   lipgloss.Color("241"), // 灰
		"medium": lipgloss.Color("220"), // 金
		"high":   lipgloss.Color("75"),  // 蓝
		"max":    lipgloss.Color("198"), // 紫红
	}
	c, ok := colors[effort]
	if !ok {
		c = lipgloss.Color("241")
	}
	return lipgloss.NewStyle().Foreground(c).Render("E:" + effort)
}

func (model Model) renderStatusBar() string {
	provider := model.snapshot.Runtime.Provider
	if provider == "" {
		provider = "round-robin"
	}
	parts := []string{provider}
	eff := model.snapshot.Runtime.Effort
	if eff == "" {
		eff = "high"
	}
	parts = append(parts, effortBadge(eff))
	if plugin := model.snapshot.Runtime.Plugin; plugin != "" && plugin != "default" {
		parts = append(parts, plugin)
	}
	tokens := model.snapshot.Runtime.Tokens
	if tokens == "" {
		tokens = "0"
	}
	parts = append(parts, "tok:"+tokens)
	if model.snapshot.Chat.Running {
		parts = append(parts, time.Since(model.snapshot.Chat.StartedAt).Round(time.Second).String())
		if q := model.snapshot.Chat.QueuedCount; q > 0 {
			parts = append(parts, fmt.Sprintf("queue:%d", q))
		}
	}
	if sessionID := model.snapshot.Session.ID; len(sessionID) > 8 {
		parts = append(parts, sessionID[len(sessionID)-8:])
	}
	if badge := goalBadge(model.snapshot); badge != "" {
		parts = append(parts, badge)
	}
	if pending := model.pendingApprovalCount(); pending > 0 {
		parts = append(parts, fmt.Sprintf("待批:%d", pending))
	}
	right := strings.Join(parts, "  ")
	left := StyleBanner.Render(" ◆ Seele") + StyleMuted.Render(fmt.Sprintf("  %s", model.snapshot.Runtime.Model))
	spacing := max(model.mainWidth()-lipgloss.Width(left)-lipgloss.Width(right)-4, 1)
	return StyleStatus.Render(left + strings.Repeat(" ", spacing) + right)
}

// queueVisibleCap 是队列面板的渲染条数上限（P2：全量遍历 InputQueue 曾把
// 帧底冲出屏幕；预算 midPanelH 与渲染共用这一个常量，口径只有一处）。
const queueVisibleCap = 10

func (model Model) renderQueue() string {
	queue := model.snapshot.Chat.InputQueue
	if len(queue) == 0 {
		return ""
	}
	hint := "  ·  Alt+Q 编辑"
	if model.queueFocus {
		hint = "  ·  ↑↓ 选择 · Shift+↑↓ 调换 · Alt+R 撤回 · Esc 退出"
	}
	selected := model.queueSelection()
	// 渲染窗口封顶 queueVisibleCap 条：只读态固定队首；焦点态窗口跟随选中行
	//（封顶后 ↑↓ 仍可达任意一条，选中行不许"选了但看不见"）。
	start := 0
	if model.queueFocus && selected >= queueVisibleCap {
		start = selected - queueVisibleCap + 1
	}
	end := min(start+queueVisibleCap, len(queue))
	var b strings.Builder
	b.WriteString(StyleMuted.Render("  queue:" + hint))
	b.WriteString("\n")
	for i := start; i < end; i++ {
		q := queue[i]
		line := fmt.Sprintf("  %d. ", i+1)
		disp := strings.ReplaceAll(q, "\n", " ")
		if len(disp) > 60 {
			disp = disp[:60] + "..."
		}
		if !model.queueFocus {
			b.WriteString(StyleMuted.Render(line + disp))
			b.WriteString("\n")
			continue
		}
		prefix, style := "  ", StyleChoiceInactive
		if i == selected {
			prefix, style = " ▸ ", StyleChoiceActive
		}
		// 选中行高亮，同时保留与只读态一致的行首缩进（3 列）。
		b.WriteString(style.Render(prefix + fmt.Sprintf("%d. ", i+1) + disp))
		b.WriteString("\n")
	}
	if hidden := len(queue) - (end - start); hidden > 0 {
		b.WriteString(StyleMuted.Render("  " + truncatedListHint(hidden)))
		b.WriteString("\n")
	}
	return b.String()
}

// truncatedListHint 是面板列表截断的统一提示词（Plan 节点树与队列表共用
// 同一份词表，不许各写各的文案）。
func truncatedListHint(hidden int) string {
	return fmt.Sprintf("· 另有 %d 条未列出", hidden)
}

func (model Model) renderInteraction() string {
	interaction := model.snapshot.Interaction
	if interaction == nil {
		return ""
	}
	var builder strings.Builder
	title := interaction.Title
	if interaction.Question != "" {
		title = interaction.Question
	}
	builder.WriteString(StyleConfirm.Render("  " + title))
	builder.WriteString("\n\n")
	if interaction.ToolName != "" {
		builder.WriteString(StyleMuted.Render("  Tool: " + interaction.ToolName))
		builder.WriteString("\n")
	}
	if interaction.Preview != "" {
		builder.WriteString(StyleToolResult.Render("  " + interaction.Preview))
		builder.WriteString("\n")
	}
	for index, option := range interaction.Options {
		prefix, style := "  ", StyleChoiceInactive
		if index == model.interactionSel {
			prefix, style = " ▸ ", StyleChoiceActive
		}
		line := fmt.Sprintf("%s%d. %s", prefix, index+1, option.Label)
		if option.Description != "" {
			line += StyleMuted.Render("  " + option.Description)
		}
		builder.WriteString(style.Render(line))
		builder.WriteString("\n")
	}
	builder.WriteString(StyleMuted.Render("  ↑↓ Enter选择 Esc取消 数字键快捷跳转"))
	return builder.String()
}

func (model Model) renderShortcuts() string {
	items := []string{"Ctrl+C copy", "Ctrl+V paste", "Alt+E effort", "Alt+G goal", "Alt+T team", "Ctrl+Q quit", "drag select"}
	if model.snapshot.Chat.Running {
		items = []string{"Ctrl+C stop", "Alt+Q queue", "Alt+E effort", "Alt+G goal", "Alt+T team", "Ctrl+Q quit"}
	}
	// 子代理读面（Alt+S）只在驱动装配了读端时进快捷键栏：没装配的键不该占位置
	// （按下去只会得到一行"未装配"）。
	if hint := subagentHintLine(model); hint != "" {
		items = append(items, hint)
	}
	// 侧栏（M5）的页脚 hint：写实际键位（F2），字符画里的 [1][2][3] 只是视觉标签，
	// 裸数字是输入框正文，不能当切页键宣传。
	if model.sidebarOpen {
		items = append(items, "F2 fold")
	} else {
		items = append(items, "F2 sidebar")
	}
	var builder strings.Builder
	for index, item := range items {
		if index > 0 {
			builder.WriteString("  ")
		}
		builder.WriteString(StyleShortcut.Render(item))
	}
	return StyleShortcutBar.Render(builder.String())
}

func (model *Model) syncView() {
	if !model.ready {
		return
	}
	atBottom := model.viewport.AtBottom()
	if model.snapshot.Interaction != nil {
		model.viewport.SetContent(model.renderInteraction())
	} else {
		model.viewport.SetContent(model.renderConversation())
	}
	model.viewport.Height = model.convHeight()
	if atBottom {
		model.viewport.GotoBottom()
	}
}

// FormatInput 格式化输入行。
func FormatInput(textareaView string) string {
	return textareaView
}

func max(first, second int) int {
	if first > second {
		return first
	}
	return second
}
