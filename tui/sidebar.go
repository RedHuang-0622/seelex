package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// sidebar.go — 主气泡流右侧的三看板侧栏（M5，2026-11-11）。
//
// 生态位：TUI 主对话列右侧的一条固定窄列，回答"后台现在有什么在动"——
// 后台定时/周期任务、子代理、队友三块看板。数据源与 GUI 同源同形：
//   - 后台异步任务 = `ScheduledTaskReader`（整张 `port.ScheduledTaskActions`，
//     TUI 只消费 List 一格，线上方法 = `schedule.list`）。板上这份快照是
//     **全局任务登记表**（与 GUI 定时任务面板同源；`schedule.registered/
//     cancelled/fired` 是 store 结构事件、不经前端事件面，前端可见载体是
//     `runtime.changed` 携带的 `Runtime.ScheduledTasks` 投影——侧栏因此
//     用 runtime.changed 叫醒 + 周期对账，不开第二条读路）；
//   - 子代理 = 复用 `subagents.go` 的同一份读面回执（`model.subsessions`，
//     `execution.subagent_list`）——侧栏不开第二条读路；
//   - 队友 = `Snapshot.Runtime.TeamworkBoard`（与 Alt+T 面板、GUI 团队看板
//     同一份权威投影，无 IO）。
//
// 纪律（与 goalteam.go/subagents.go 同一条口径）：
//   - **纯投影 + 只读**：不提交输入、不改后端状态、不新增只对终端生效的业务事实；
//   - **不自持业务状态**：任务回执是"最近一次读"（错误时清空，不拿旧值冒充），
//     子代理直接读 `subagents.go` 的那份回执，队友只读会话快照；
//   - **键盘让位**：侧栏只认 F2（开合）、Tab（轮换，suggMode 时让位给建议）、
//     Esc（关闭）、Alt+1/2/3（跳页）——裸数字 1/2/3 是输入框的正文（composer
//     是常驻焦点，不能被侧栏劫持成切页键），审批/队列/输入的键位全部让位；
//   - **三档布局**（常量+注释，窄终端隐藏）：宽度 < sidebarColumnMinWidth 时
//     侧栏整列隐藏（主区占满）；≥ sidebarStackMinWidth 时三块纵向堆叠同屏；
//     中间档只显示当前页（Tab/Alt+N 轮换）。F2 手动折叠/展开。

const (
	// sidebarWidth 是侧栏列的总宽（含圆角边框 2 列）。
	sidebarWidth = 32
	// sidebarColumnMinWidth 是侧栏出现的最小终端宽：低于它主区连自己的正文
	// 都摆不下，侧栏自动隐藏（窄终端行为）。
	sidebarColumnMinWidth = 90
	// sidebarStackMinWidth 是三块纵向堆叠（字符画形态）的最小终端宽：
	// 中间档只显示当前页，Tab/Alt+N 轮换。
	sidebarStackMinWidth = 116
	// sidebarRowLimit 是单节列出的行数上限（实际预算还会按屏高再收）。
	sidebarRowLimit = 10
)

// 侧栏三页。词与 Alt+G/Alt+T/Alt+S 面板不是同一根轴（面板是"上下文弹层"，
// 侧栏是"常驻列"），因此用独立词，不复用 panel* 常量。
const (
	sidebarPageTasks     = "tasks"
	sidebarPageSubagents = "subagents"
	sidebarPageTeamwork  = "teamwork"
)

// sidebarPages 是三页的固定顺序（Tab 轮换与 Alt+N 跳页共用这一份顺序）。
var sidebarPages = [...]string{sidebarPageTasks, sidebarPageSubagents, sidebarPageTeamwork}

var (
	sidebarBox = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("#4B5563"))
	sidebarTabActive = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#A78BFA"))
)

// sessionRowVisible 是**会话列表过滤的唯一判据**（B8-1，plan E11）：hub 的
// `session.list` 保留下级会话行（B4 已反转服务端过滤），客户端自己按
// `is_subsession` 剔除。TUI 的两处消费点（`pendingSessions` 的目录行、
// `enterSession` 的自动选会话）都调用它，不再各写一份 if。
//
// 与 GUI 的关系：同一语义在 `gui/frontend/dist/session-list-filter.js` 的
// `sessionListRows`。跨语言不能共用代码，因此两侧用例钉同一张输入/输出表——
// 下级剔除、顶层保留、pending 照常保留、字段缺失按顶层、字段只认布尔 true
// （`tui/session_list_filter_test.go` 与 `session-list-filter.test.mjs`）。
func sessionRowVisible(isSubsession bool) bool { return !isSubsession }

// sidebarTaskListMsg 是一次 `schedule.list` 的读取结果。
//
// SessionID 原样带回：结果回来时视图可能已经切到别的会话，那时这份读数属于
// 上一个会话，直接丢掉（口径同 subagentListMsg——把别的会话的读数画到这一屏
// 是最典型的串会话误读）。注意登记表本身是全局的；会话键在这里只回答
// "这次读是谁发起的"，不改变登记表的归属。
type sidebarTaskListMsg struct {
	sessionID string
	tasks     []dto.ScheduledTaskStatus
	err       error
}

// sidebarTickMsg 是侧栏任务页自己的刷新节拍（与运行态 tick 分开：不跑回合也要能刷）。
type sidebarTickMsg time.Time

// fetchScheduledTasks 发一次 `schedule.list`（IO 只在 Cmd 里，Update 不做阻塞调用）。
func fetchScheduledTasks(reader ScheduledTaskReader, sessionID string) tea.Cmd {
	return func() tea.Msg {
		tasks, err := reader.ListScheduledTasksFor(context.Background(), sessionID)
		return sidebarTaskListMsg{sessionID: sessionID, tasks: tasks, err: err}
	}
}

// sidebarTickEvery 排下一次刷新节拍。节奏复用 subagentRefreshEvery（3s），
// 不引入第二种刷新节奏。
func sidebarTickEvery() tea.Cmd {
	return tea.Tick(subagentRefreshEvery, func(at time.Time) tea.Msg { return sidebarTickMsg(at) })
}

// ---------------------------------------------------------------------------
// 可见性与布局
// ---------------------------------------------------------------------------

// sidebarColumnActive 报告终端宽度够不够放下侧栏列。
func (model Model) sidebarColumnActive() bool { return model.width >= sidebarColumnMinWidth }

// sidebarStacked 报告当前是否三块纵向堆叠同屏（宽终端形态）。
func (model Model) sidebarStacked() bool { return model.width >= sidebarStackMinWidth }

// sidebarVisible 报告侧栏此刻是否真的在屏上（开 + 宽度够）。
func (model Model) sidebarVisible() bool { return model.sidebarOpen && model.sidebarColumnActive() }

func (model Model) sidebarShowsTasks() bool {
	return model.sidebarVisible() && model.sidebarPage == sidebarPageTasks
}

func (model Model) sidebarShowsSubagents() bool {
	return model.sidebarVisible() && model.sidebarPage == sidebarPageSubagents
}

// mainWidth 是主对话列的宽度：侧栏在屏上时让出 sidebarWidth 列，
// 否则占满整个终端。
func (model Model) mainWidth() int {
	if model.sidebarVisible() {
		return max(model.width-sidebarWidth, 1)
	}
	return model.width
}

// ---------------------------------------------------------------------------
// 键位（F2 / Tab / Esc / Alt+1..3；其余全部让位）
// ---------------------------------------------------------------------------

// handleSidebarKey 处理侧栏的按键。handled=false 表示该键不属于侧栏
// （调用方按常规继续处理——审批/队列/输入的键位全部让位）。
func (model Model) handleSidebarKey(message tea.KeyMsg) (bool, tea.Model, tea.Cmd) {
	key := message.String()
	if model.snapshot.Interaction != nil {
		// 待批选择在前：侧栏这会儿什么都不认（审批弹窗的 Esc/数字键才是那一步的出口）。
		return false, model, nil
	}
	if model.queueFocus {
		// 队列焦点在前：Esc/数字键是队列编辑的出口，侧栏只让位。
		return false, model, nil
	}
	if !model.sidebarOpen || !model.sidebarColumnActive() {
		// 折叠或宽度不够（侧栏不在屏上）：只认 F2 开关，不吞别的键——
		// 隐藏的列不该偷走 Esc/Tab。
		if key == "f2" {
			updated, command := model.openSidebar()
			return true, updated, command
		}
		return false, model, nil
	}
	switch key {
	case "f2", "esc":
		model.sidebarOpen = false
		return true, model, nil
	case "tab":
		if model.suggMode {
			// 建议模式先行：Tab 先接建议（既有行为不变，侧栏不抢）。
			return false, model, nil
		}
		model.sidebarPage = sidebarNextPage(model.sidebarPage)
		updated, command := model.refreshSidebarActive()
		return true, updated, command
	case "alt+1", "alt+2", "alt+3":
		var index int
		switch key {
		case "alt+1":
			index = 0
		case "alt+2":
			index = 1
		default:
			index = 2
		}
		model.sidebarPage = sidebarPages[index]
		updated, command := model.refreshSidebarActive()
		return true, updated, command
	}
	return false, model, nil
}

// sidebarNextPage 是 Tab 轮换的下一页（固定顺序循环）。
func sidebarNextPage(page string) string {
	for index, candidate := range sidebarPages {
		if candidate == page {
			return sidebarPages[(index+1)%len(sidebarPages)]
		}
	}
	return sidebarPages[0]
}

// openSidebar 打开侧栏并按当前页拉一次（IO 在 Cmd 里）。
//
// 未装配时不排命令：没有读端就没有"等结果"这回事，面板直接给未装配自述
// （判据同 Subagents / ToolRecord 的退场口径）。
func (model Model) openSidebar() (Model, tea.Cmd) {
	model.sidebarOpen = true
	model.uiError = ""
	return model.refreshSidebarActive()
}

// refreshSidebarActive 按"当前页"决定要不要读（teamwork 页没有 IO 读面）。
// 返回更新后的模型（任务页会置 loading）与刷新命令。
func (model Model) refreshSidebarActive() (Model, tea.Cmd) {
	if !model.sidebarVisible() {
		return model, nil
	}
	switch model.sidebarPage {
	case sidebarPageTasks:
		if model.deps.ScheduledTasks == nil {
			return model, nil
		}
		model.sidebarTasksLoading = true
		model.sidebarTasksErr = ""
		return model, fetchScheduledTasks(model.deps.ScheduledTasks, model.currentSessionID())
	case sidebarPageSubagents:
		// 子代理页**复用** subagents.go 的同一份读面回执（不开第二条读路）。
		return model, model.refreshSubagents()
	default:
		return model, nil
	}
}

// sidebarRefreshOnEvent 是"有事件到达时要不要再读一次任务表"的唯一判据：
// 任务页可见 + 读端已装配 → 重读一次 `schedule.list`。任务的推流是 store
// 结构事件（schedule.registered/cancelled/fired），不经前端事件面；前端可见
// 载体是 runtime.changed 携带的 Runtime.ScheduledTasks 投影——事件在这里只当
// "叫醒"，真正的新读数仍来自板上登记表（读面是拉）。
func (model Model) sidebarRefreshOnEvent() tea.Cmd {
	if !model.sidebarShowsTasks() || model.deps.ScheduledTasks == nil {
		return nil
	}
	return fetchScheduledTasks(model.deps.ScheduledTasks, model.currentSessionID())
}

// applySidebarTaskList 把一次 `schedule.list` 读数落到侧栏状态上。
//
// 三种出口分开：读失败 → 记错并清空列表（不拿旧数据冒充新读数）；
// 发起会话不匹配 → 整条丢掉；成功 → 换列表（空表是合法常态）。
func (model Model) applySidebarTaskList(message sidebarTaskListMsg) Model {
	if message.sessionID != "" && message.sessionID != model.currentSessionID() {
		return model
	}
	model.sidebarTasksLoading = false
	if message.err != nil {
		model.sidebarTasksErr = message.err.Error()
		model.sidebarTasks = nil
		return model
	}
	model.sidebarTasksErr = ""
	model.sidebarTasks = message.tasks
	return model
}

// syncSidebarLayout 在侧栏开合或终端宽度变化后对齐主区宽度：viewport 与输入框
// 都以 mainWidth 为准（侧栏占掉右侧一列时主区必须收窄，否则两列重叠）。
func (model *Model) syncSidebarLayout() {
	width := model.mainWidth()
	model.viewport.Width = max(width, 1)
	model.textarea.SetWidth(max(width-4, 1))
}

// ---------------------------------------------------------------------------
// 渲染
// ---------------------------------------------------------------------------

// sidebarView 渲染侧栏整列（空串 = 不在屏上，主区占满）。
func (model Model) sidebarView() string {
	if !model.sidebarVisible() {
		return ""
	}
	w := sidebarWidth - 2 // 圆角边框左右各占 1 列
	sections := 1
	pages := []string{model.sidebarPage}
	if model.sidebarStacked() {
		sections = len(sidebarPages)
		pages = sidebarPages[:]
	}
	budget := model.sidebarRowBudget(sections)
	blocks := []string{model.sidebarTabStrip()}
	for _, page := range pages {
		blocks = append(blocks, strings.Join(model.sidebarSection(page, w, budget), "\n"))
	}
	return sidebarBox.Width(w).Render(lipgloss.JoinVertical(lipgloss.Left, blocks...))
}

// sidebarRowBudget 按屏高给出每节可列的行数：整屏减去状态行/分隔线/输入框等
// 固定开销，再按节数均分、各扣一行节标题。侧栏比主区高会把整屏撑破，这里
// 预算就是"宁少勿溢"的口径。
func (model Model) sidebarRowBudget(sections int) int {
	budget := model.height - 8
	if budget < 2 {
		budget = 2
	}
	per := budget/sections - 1
	if per < 1 {
		per = 1
	}
	if per > sidebarRowLimit {
		per = sidebarRowLimit
	}
	return per
}

// sidebarTabStrip 是页签行：三页的键位标签（[1]任务 [2]子代理 [3]队友）。
// 字符画里的 [N] 是视觉标签，实际按键是 Alt+N（裸数字是输入框正文）——
// 页脚 hint 行写实际键位，不写会误导的裸数字。
func (model Model) sidebarTabStrip() string {
	words := [...]string{"任务", "子代理", "队友"}
	var parts []string
	for index, page := range sidebarPages {
		label := " " + words[index]
		if page == model.sidebarPage {
			parts = append(parts, sidebarTabActive.Render("▸"+words[index]))
			continue
		}
		parts = append(parts, StyleMuted.Render(label))
	}
	return strings.Join(parts, " ")
}

// sidebarSection 渲染一节的行集合（标题 + 内容行）。
func (model Model) sidebarSection(page string, w, budget int) []string {
	switch page {
	case sidebarPageTasks:
		return model.sidebarTaskSection(w, budget)
	case sidebarPageSubagents:
		return model.sidebarSubagentSection(w, budget)
	default:
		return model.sidebarTeamSection(w, budget)
	}
}

// sidebarTaskSection 渲染「后台异步任务」一节（schedule.list 读回执投影）。
//
// 四种空态分开：未装配（读端没接上）/ 读取失败（板子没答上）/ 正在读取 /
// 空登记表——"没有任务"是合法常态，不能被画成故障，反之亦然。
func (model Model) sidebarTaskSection(w, budget int) []string {
	if model.deps.ScheduledTasks == nil {
		return []string{StyleMuted.Render(truncateWidth("· 任务  未装配：没有 schedule.list 读端", w))}
	}
	if model.sidebarTasksErr != "" {
		return []string{
			StyleError.Render(truncateWidth("· 任务  读取失败："+model.sidebarTasksErr, w)),
			StyleMuted.Render(truncateWidth("· 这不是「没有任务」——板子没答上这一读", w)),
		}
	}
	if len(model.sidebarTasks) == 0 {
		head := "· 任务  没有登记的定时/周期任务"
		if model.sidebarTasksLoading {
			head = "· 任务  正在读取登记表…"
		}
		return []string{StyleMuted.Render(truncateWidth(head, w))}
	}
	lines := []string{StyleTaskRunning.Render(truncateWidth(
		fmt.Sprintf("◆ 任务 %d", len(model.sidebarTasks)), w))}
	shown := 0
	for _, task := range sortSidebarTasks(model.sidebarTasks) {
		if shown >= budget {
			break
		}
		lines = append(lines, model.sidebarTaskLine(task, w))
		shown++
	}
	if hidden := len(model.sidebarTasks) - shown; hidden > 0 {
		lines = append(lines, StyleMuted.Render(truncateWidth(
			fmt.Sprintf("· 另有 %d 条未列出（按注意力排序）", hidden), w)))
	}
	return lines
}

// sortSidebarTasks 是任务行的排序：注意力层降序，同层按下次触发时间升序
// （越早该醒的越靠上）；从未排期的（零值 NextRunAt）垫底。稳定排序：同键
// 输入保持登记表原序，不制造重排噪音。
func sortSidebarTasks(tasks []dto.ScheduledTaskStatus) []dto.ScheduledTaskStatus {
	sorted := append([]dto.ScheduledTaskStatus(nil), tasks...)
	sort.SliceStable(sorted, func(i, j int) bool {
		ti, tj := taskAttentionTier(sorted[i]), taskAttentionTier(sorted[j])
		if ti != tj {
			return ti > tj
		}
		return sidebarNextRunKey(sorted[i]).Before(sidebarNextRunKey(sorted[j]))
	})
	return sorted
}

// sidebarNextRunKey 给出排序用的下次触发时间；没排期的给一个遥远的未来值，
// 让它们稳定地排在有排期者之后。
func sidebarNextRunKey(task dto.ScheduledTaskStatus) time.Time {
	if task.NextRunAt.IsZero() {
		return time.Now().AddDate(100, 0, 0)
	}
	return task.NextRunAt
}

// taskAttentionTier 把一条定时/周期任务折成注意力层。
//
// 词面与工作项/子代理不同（任务是两个布尔位 + 上次运行结果枚举，不是状态词），
// 因此这条判据是侧栏自己的，但输出同一个四层口径：
//   - 正在跑 → ⟳ 运行中；
//   - 启用中且上次跑失败 → 🔔 提请注意（停用的任务不算：它是被主人停掉的，
//     不是故障）；
//   - 其余（停用 / 等下次触发）→ · 空闲。
func taskAttentionTier(task dto.ScheduledTaskStatus) attentionTier {
	switch {
	case task.Running:
		return attentionRunning
	case task.Enabled && task.LastStatus == dto.ScheduleRunFailed:
		return attentionNeedsAttention
	default:
		return attentionIdle
	}
}

// taskTierDetail 是任务行的状态短语。它与 taskAttentionTier 同一层口径：
// 层说什么，短语就说什么，不出现"层画 · 短语喊故障"的互相矛盾。
func taskTierDetail(task dto.ScheduledTaskStatus, tier attentionTier) string {
	switch {
	case tier == attentionRunning:
		return "运行中"
	case tier == attentionNeedsAttention:
		return "上次失败"
	case !task.Enabled:
		return "停用"
	case !task.NextRunAt.IsZero():
		return "下次 " + task.NextRunAt.Local().Format("01-02 15:04")
	default:
		return "待跑"
	}
}

// sidebarTaskLine 渲染一行任务：符号 + 名称 + 状态短语。
func (model Model) sidebarTaskLine(task dto.ScheduledTaskStatus, w int) string {
	tier := taskAttentionTier(task)
	text := fmt.Sprintf("%s %s · %s",
		tier.symbol(), fallback(task.Name, "—"), taskTierDetail(task, tier))
	return tierStyle(tier).Render(truncateWidth(text, w))
}

// sidebarSubagentSection 渲染「子代理」一节。
//
// 数据源是 subagents.go 的同一份读面回执（model.subsessions），空态/故障态
// 与面板同一条口径，这里只换一种更窄的排版。
func (model Model) sidebarSubagentSection(w, budget int) []string {
	if model.deps.Subagents == nil {
		return []string{StyleMuted.Render(truncateWidth("· 子代理  未装配：没有 execution.subagent_list 读端", w))}
	}
	if model.subsessErr != "" {
		return []string{
			StyleError.Render(truncateWidth("· 子代理  读取失败："+model.subsessErr, w)),
			StyleMuted.Render(truncateWidth("· 这不是「没有子代理」——板子没答上这一读", w)),
		}
	}
	if len(model.subsessions) == 0 {
		head := fmt.Sprintf("· 子代理  会话 %s 名下没有子代理", fallback(model.currentSessionID(), "—"))
		if model.subsessLoading {
			head = "· 子代理  正在读取…"
		}
		return []string{StyleMuted.Render(truncateWidth(head, w))}
	}
	running, done, failed, queued := subagentStateCounts(model.subsessions)
	lines := []string{StyleTaskRunning.Render(truncateWidth(
		fmt.Sprintf("◆ 子代理 %d · 跑%d 排%d 完%d 败%d",
			len(model.subsessions), running, queued, done, failed), w))}
	shown := 0
	for index, summary := range model.subsessions {
		if shown >= budget {
			break
		}
		lines = append(lines, sidebarSubagentLine(summary, index == model.subsessSel, w))
		shown++
	}
	if hidden := len(model.subsessions) - shown; hidden > 0 {
		lines = append(lines, StyleMuted.Render(truncateWidth(
			fmt.Sprintf("· 另有 %d 个未列出（Alt+S 可选行）", hidden), w)))
	}
	return lines
}

// sidebarSubagentLine 渲染一行子代理：选中标记 + 注意力符号 + 身份（角色优先，
// 没有角色用子代理 ID）+ 状态短语。身份词表与面板同一条（subagentStateLabel）。
func sidebarSubagentLine(summary contracthub.SubsessionSummary, selected bool, w int) string {
	tier := attentionTierOf(summary.State)
	name := fallback(summary.SubID, "—")
	if role := strings.TrimSpace(summary.Role); role != "" {
		name = role
	}
	marker := " "
	if selected {
		marker = "▸"
	}
	text := fmt.Sprintf("%s%s %s · %s",
		marker, tier.symbol(), name, subagentStateLabel(summary.State))
	return tierStyle(tier).Render(truncateWidth(text, w))
}

// sidebarTeamSection 渲染「队友」一节（Snapshot.Runtime.TeamworkBoard 投影）。
//
// 在编成员逐行：注意力符号 + 角色 + 层短语 + 未完成的队列。空态与 Alt+T
// 面板同一句话（没有团队计划时不说成"没有队友"）。
func (model Model) sidebarTeamSection(w, budget int) []string {
	board := model.snapshot.Runtime.TeamworkBoard
	if board == nil || (len(board.Milestones) == 0 && len(board.WorkItems) == 0) {
		return []string{StyleMuted.Render(truncateWidth("· 队友  当前会话没有团队计划（team_plan 还没排过活）", w))}
	}
	var members []dto.TeamworkMemberView
	for _, member := range board.Members {
		if rosterMember(member) {
			members = append(members, member)
		}
	}
	if len(members) == 0 {
		return []string{StyleMuted.Render(truncateWidth(
			fmt.Sprintf("· 队友  计划 v%d · 工作项 %d · 无在编成员", board.Version, len(board.WorkItems)), w))}
	}
	lines := []string{StyleTaskRunning.Render(truncateWidth(
		fmt.Sprintf("◆ 队友  计划 v%d · %d 人", board.Version, len(members)), w))}
	shown := 0
	for _, member := range members {
		if shown >= budget {
			break
		}
		lines = append(lines, model.sidebarMemberLine(member, w))
		shown++
	}
	if hidden := len(members) - shown; hidden > 0 {
		lines = append(lines, StyleMuted.Render(truncateWidth(
			fmt.Sprintf("· 另有 %d 位未列出（Alt+T 看全）", hidden), w)))
	}
	return lines
}

// sidebarMemberLine 渲染一行队友。
func (model Model) sidebarMemberLine(member dto.TeamworkMemberView, w int) string {
	tier := teammateAttentionTier(member, model.snapshot.Runtime.TeamworkBoard.WorkItems)
	queue := "队列空"
	if len(member.Queue) > 0 {
		queue = "队列 " + strings.Join(member.Queue, "→")
	}
	text := fmt.Sprintf("%s %s · %s · %s",
		tier.symbol(), fallback(member.Role, "—"), tier.label(), queue)
	return tierStyle(tier).Render(truncateWidth(text, w))
}

// tierStyle 把注意力层映到行样式：🔔 红、⟳ 琥珀、✔ 绿、· 灰。样式是
// 渲染件自己的事，层判定不在这里（判据在 attentionTierOf 一族）。
func tierStyle(tier attentionTier) lipgloss.Style {
	switch tier {
	case attentionNeedsAttention:
		return StyleError
	case attentionRunning:
		return StyleTaskRunning
	case attentionDone:
		return StyleTaskDone
	default:
		return StyleMuted
	}
}

// truncateWidth 按显示宽度截断一行（CJK 按 2 列计；一行放不下时以 … 收尾）。
// 侧栏是固定窄列，按 rune 截断的 oneLine 会让 CJK 行溢出列宽，这里必须按
// 显示宽度算。行文先纯文本后样式渲染，截断不吃 ANSI 序列。
func truncateWidth(text string, limit int) string {
	if limit <= 0 || lipgloss.Width(text) <= limit {
		return text
	}
	runes := []rune(text)
	for len(runes) > 0 && lipgloss.Width(string(runes)) > limit-1 {
		runes = runes[:len(runes)-1]
	}
	return string(runes) + "…"
}
