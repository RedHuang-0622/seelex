package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// subagents.go — **子代理读面**（Alt+S 面板，2026-11-09，wi-m3-front）。
//
// 生态位：驱动形态下"当前会话名下有哪些子代理、各自到哪一步"的终端读面。
// 数据源**只有一条**：`execution.subagent_list` 的回执（`contract/hub.SubagentListResult`），
// 也就是板上索引行 `SessionEntry.Subsessions` 的那份摘要投影
// （`board.state` 的 `Sessions[].subsessions` 与它同源同形）。
//
// 五条纪律（违反任何一条都会退回"第二份事实"）：
//  1. **不自造字段**：行里只出现 `SubsessionIdentity` 的六格 + state/seq/updated_at；
//     身份段缺席（老宿主只报 sub_id）时照实显示占位符，不猜、不补；
//  2. **详情另开一条路是错的**：`host.query{op:"subagent.detail"}` 已砍（2026-11-02），
//     详情就是选中那一行的摘要——state / seq / updated_at 直接读它；
//  3. **读面是拉**：面板打开时按 `subagentRefreshEvery` 周期重读一次那份投影；
//     进度增量由 hub 侧（`host.subsession.progress`）维护进摘要，视图不缓存、不自算；
//  4. **不绕回进程内快照**：这里没有 `application.SubagentDetail` 那一套树；
//  5. **空态有话说**：`Subsessions` 为 `[]` 是常态（这个会话没起过子代理），
//     给明确空态文案，不留空白面板。
//
// 未装配（`Dependencies.Subagents == nil`）时同样给一行自述：用户按了 Alt+S 就该知道
// "这里为什么是空的"——是没起子代理，还是驱动没接上这条读面。

const (
	// subagentRefreshEvery 是面板打开时的拉取周期：进度是推的，视图是拉的。
	// 3s 与运行态 tick 同拍（`tickEvery(3*time.Second)`），不引入第二种节奏。
	subagentRefreshEvery = 3 * time.Second
	// subagentDetailLines 是列表之外详情区占的行数预算（表头 + 详情 + 提示）。
	subagentDetailLines = 3
)

// subagentListMsg 是一次 `execution.subagent_list` 的读取结果。
//
// SessionID 原样带回：结果回来时视图可能已经切到别的会话，那时这份读数属于
// 上一个会话，直接丢掉——把别人的子代理画到这一屏是最典型的串会话误读。
type subagentListMsg struct {
	sessionID string
	result    contracthub.SubagentListResult
	err       error
}

// subagentTickMsg 是面板自己的刷新节拍（与运行态 tick 分开：不跑回合也要能刷）。
type subagentTickMsg time.Time

// fetchSubagentList 发一次读（IO 只在 Cmd 里，Update 不做阻塞调用）。
func fetchSubagentList(lister SubagentLister, sessionID string) tea.Cmd {
	return func() tea.Msg {
		result, err := lister.SubagentList(context.Background(), sessionID)
		return subagentListMsg{sessionID: sessionID, result: result, err: err}
	}
}

// subagentTickEvery 排下一次刷新节拍。
func subagentTickEvery() tea.Cmd {
	return tea.Tick(subagentRefreshEvery, func(at time.Time) tea.Msg { return subagentTickMsg(at) })
}

// currentSessionID 是读面的会话键：快照里的视图会话身份（驱动侧同一套归属判定）。
func (model Model) currentSessionID() string { return model.snapshot.Session.ID }

// openSubagents 打开子代理面板并按当前会话拉一次。
//
// 未装配时**不排命令**：没有读端就没有"等结果"这回事，面板直接给未装配自述。
func (model Model) openSubagents() (Model, tea.Cmd) {
	model.panel = panelSubagents
	model.subsessSel = 0
	model.uiError = ""
	if model.deps.Subagents == nil {
		return model, nil
	}
	model.subsessLoading = true
	model.subsessErr = ""
	return model, tea.Batch(fetchSubagentList(model.deps.Subagents, model.currentSessionID()), subagentTickEvery())
}

// refreshSubagents 在面板开着时重读一次（节拍到了 / 有事件到达）。
func (model Model) refreshSubagents() tea.Cmd {
	if model.deps.Subagents == nil {
		return nil
	}
	return fetchSubagentList(model.deps.Subagents, model.currentSessionID())
}

// subagentRefreshOnEvent 是"有事件到达时要不要再读一次"的唯一判据：
// 面板或侧栏子代理页可见 + 读端已装配 → 重读。进度不进事件库（§6.3），因此事件
// 只当"叫醒"，真正的新读数仍然来自板上那一行摘要——视图不自己累加 seq/state。
func (model Model) subagentRefreshOnEvent() tea.Cmd {
	if model.panel != panelSubagents && !model.sidebarShowsSubagents() {
		return nil
	}
	return model.refreshSubagents()
}

// applySubagentList 把一次读数落到面板状态上。
//
// 三种出口分开：读失败 → 记错并清空列表（不拿旧数据冒充新读数）；
// 会话不匹配 → 整条丢掉；成功 → 换列表并钳住选中行。
func (model Model) applySubagentList(message subagentListMsg) Model {
	if message.sessionID != "" && message.sessionID != model.currentSessionID() {
		return model
	}
	model.subsessLoading = false
	if message.err != nil {
		model.subsessErr = message.err.Error()
		model.subsessions = nil
		model.subsessSel = 0
		return model
	}
	model.subsessErr = ""
	model.subsessions = message.result.Subsessions
	model.subsessSel = clampSelection(model.subsessSel, len(model.subsessions))
	return model
}

// clampSelection 把选中行钳进 [0, length-1]；空列表时归零。
func clampSelection(selected, length int) int {
	if length <= 0 {
		return 0
	}
	if selected < 0 {
		return 0
	}
	if selected >= length {
		return length - 1
	}
	return selected
}

// selectedSubsession 返回当前选中的那一行（空列表 → 零值 + false）。
func (model Model) selectedSubsession() (contracthub.SubsessionSummary, bool) {
	if len(model.subsessions) == 0 {
		return contracthub.SubsessionSummary{}, false
	}
	return model.subsessions[clampSelection(model.subsessSel, len(model.subsessions))], true
}

// moveSubagentSelection 上下移动选中行（列表为空时什么都不做）。
func (model Model) moveSubagentSelection(delta int) Model {
	if len(model.subsessions) == 0 {
		return model
	}
	model.subsessSel = clampSelection(model.subsessSel+delta, len(model.subsessions))
	return model
}

// subagentPanelLines 渲染子代理面板：一行表头 + 每子代理一行 + 选中那条的详情行。
//
// 行数预算与其它面板一致（`panelLineLimit`）：列表超预算时折叠成一行，
// 详情行**始终**留在可见范围内（它是这个面板的真正内容）。
func (model Model) subagentPanelLines() []string {
	width := model.textLimit()
	sessionID := model.currentSessionID()

	// 未装配：明确说是"读端没接上"，不是"没有子代理"。
	if model.deps.Subagents == nil {
		return []string{
			StyleMuted.Render(oneLine("  ◆ 子代理  未装配：执行层还没有交出 execution.subagent_list 的读端（驱动形态待接线）", width)),
			StyleMuted.Render("  ·  Esc 关闭"),
		}
	}
	if model.subsessErr != "" {
		return []string{
			StyleError.Render(oneLine("  ◆ 子代理  读取失败："+model.subsessErr, width)),
			StyleMuted.Render(oneLine("  ·  这不是「没有子代理」——板子/驱动没答上这一读", width)),
			StyleMuted.Render("  ·  Esc 关闭"),
		}
	}
	if len(model.subsessions) == 0 {
		// 空态：`Subsessions` 为 `[]` 是常态，给明确的自述而不是空白面板。
		head := fmt.Sprintf("  ◆ 子代理  会话 %s 名下没有子代理（没起过 subagent / teammate 子进程）",
			fallback(sessionID, "—"))
		if model.subsessLoading {
			head = fmt.Sprintf("  ◆ 子代理  正在读取会话 %s 的子代理…", fallback(sessionID, "—"))
		}
		return []string{
			StyleMuted.Render(oneLine(head, width)),
			StyleMuted.Render("  ·  Esc 关闭"),
		}
	}

	running, done, failed, queued := subagentStateCounts(model.subsessions)
	header := fmt.Sprintf("  ◆ 子代理  会话 %s · %d 个 · 跑 %d/排 %d/完 %d/败 %d",
		fallback(sessionID, "—"), len(model.subsessions), running, queued, done, failed)
	lines := []string{StyleTaskRunning.Render(oneLine(header, width))}

	// 列表行：身份六格（缺的给占位符）+ state + seq。预算扣除详情那几行。
	budget := panelLineLimit - subagentDetailLines
	shown := 0
	for index, summary := range model.subsessions {
		if index >= budget {
			break
		}
		lines = append(lines, StyleMuted.Render(oneLine(subagentListLine(summary,
			index == model.subsessSel), width)))
		shown++
	}
	if hidden := len(model.subsessions) - shown; hidden > 0 {
		lines = append(lines, StyleMuted.Render(fmt.Sprintf("  ·  另有 %d 个未列出（↑↓ 移动选中，详情跟手）", hidden)))
	}

	// 详情：就是选中那一行的摘要——state / seq / updated_at（**不走**已砍的 host.query）。
	selected, ok := model.selectedSubsession()
	if ok {
		lines = append(lines, StyleChoiceInactive.Render(oneLine(
			fmt.Sprintf("  ▸ 详情 %s · 更新 %s",
				subagentDetailText(selected), shortSubsessionTime(selected.UpdatedAt)), width)))
	}
	lines = append(lines, StyleMuted.Render("  ·  ↑↓ 选择 · Alt+S / Esc 关闭"))
	return clampLines(lines, panelLineLimit)
}

// subagentListLine 是列表里的一行：`▸/·` + id + role + kind + pid + 工作项 + state + seq。
//
// 每一格都直接来自 `SubsessionSummary`；身份段缺席（老宿主）时写 `—`，
// 不写"未知/空"这种自造词（它们是"没上报"，不是"查不到"）。
func subagentListLine(summary contracthub.SubsessionSummary, selected bool) string {
	marker := "  ·"
	if selected {
		marker = "  ▸"
	}
	pid := "—"
	if summary.PID > 0 {
		pid = fmt.Sprint(summary.PID)
	}
	return fmt.Sprintf("%s %-14s %-8s %-8s pid %-6s %-12s %-4s seq %d",
		marker,
		fallback(summary.SubID, "—"),
		subagentRoleLabel(summary.Role, "—"),
		fallback(summary.Kind, "—"),
		pid,
		fallback(summary.WorkItemID, "—"),
		subagentStateLabel(summary.State),
		summary.Seq)
}

// subagentStateLabel 把契约词表翻成终端短标签。词表只有一份
// （`contract/hub.SubsessionStates()`）：认得翻，认不得原样显示，不吞事实。
func subagentStateLabel(state string) string {
	switch state {
	case contracthub.SubsessionStateQueued:
		return "排队"
	case contracthub.SubsessionStateRunning:
		return "运行"
	case contracthub.SubsessionStateDone:
		return "完成"
	case contracthub.SubsessionStateFailed:
		return "失败"
	case "":
		return "未上报"
	default:
		return state
	}
}

// subagentStateCounts 数四种运行态（表头用；词表外的取值不计入任何一格）。
func subagentStateCounts(subsessions []contracthub.SubsessionSummary) (running, done, failed, queued int) {
	for _, summary := range subsessions {
		switch summary.State {
		case contracthub.SubsessionStateRunning:
			running++
		case contracthub.SubsessionStateDone:
			done++
		case contracthub.SubsessionStateFailed:
			failed++
		case contracthub.SubsessionStateQueued:
			queued++
		}
	}
	return running, done, failed, queued
}

// shortSubsessionTime 只保留日期与分钟（终端一行放不下秒）；nil 或零值 → "—"，
// 不把"没有更新时间"渲染成一个具体时刻（`UpdatedAt` 是指针，nil = 键都没落下来）。
func shortSubsessionTime(at *time.Time) string {
	if at == nil || at.IsZero() {
		return "—"
	}
	return at.Local().Format("01-02 15:04")
}

// subagentHintLine 是快捷键栏里的那一格（面板之外也要能看出这条读面存在）。
func subagentHintLine(model Model) string {
	if model.deps.Subagents == nil {
		return ""
	}
	return "Alt+S subs"
}

// subagentDetailText 把选中那条压成一段不含空白的可断言文本（测试与日志共用口径）。
func subagentDetailText(summary contracthub.SubsessionSummary) string {
	return strings.Join([]string{
		fallback(summary.SubID, "—"),
		subagentStateLabel(summary.State),
		fmt.Sprintf("seq %d", summary.Seq),
	}, " · ")
}
