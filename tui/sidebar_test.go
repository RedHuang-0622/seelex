package tui

// sidebar_test.go — 侧栏三看板（M5）的验收。
//
// 口径（与 `tui/sidebar.go` 的注释一一对应）：
//   - 任务页只消费 `ScheduledTaskReader`（整张 `port.ScheduledTaskActions`）的
//     List 一格；回执是"最近一次读"（错误清空列表，不拿旧值冒充）；
//   - 行排序 = 注意力层降序 + 下次触发时间升序（四层口径与 Alt+T 共用
//     attentionTier 一族，本文件同时钉住分层函数本身）；
//   - 键位只有 F2/Tab/Esc/Alt+N：审批（Interaction）、队列焦点、建议模式
//     （Tab 接建议）与输入正文（裸数字）全部让位；
//   - 子代理页复用 subagents.go 的同一份回执，不另持状态、不开第二条读路；
//   - 队友页读 Snapshot.Runtime.TeamworkBoard，注意力分层覆盖成员状态与
//     名下工作项（中断/卡点提请注意）；
//   - 窄终端侧栏隐藏：主区占满，隐藏的列不吞键。

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// fakeScheduledTasks 是定时任务读面的假实现（整张 ScheduledTaskActions 四格）：
// List 按调用次序交回预备好的回执（最后一个回执重复交出），写三格没有 UI 路径、
// 只记录调用——测试断言它们不被侧栏触碰。
type fakeScheduledTasks struct {
	results    [][]dto.ScheduledTaskStatus
	err        error
	calls      int
	sessionIDs []string
}

func (fake *fakeScheduledTasks) ListScheduledTasksFor(_ context.Context, sessionID string) ([]dto.ScheduledTaskStatus, error) {
	fake.sessionIDs = append(fake.sessionIDs, sessionID)
	index := fake.calls
	if index >= len(fake.results) {
		index = len(fake.results) - 1
	}
	fake.calls++
	if fake.err != nil {
		return nil, fake.err
	}
	return fake.results[index], nil
}

func (fake *fakeScheduledTasks) ScheduleTaskFor(context.Context, string, dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error) {
	return nil, errors.New("sidebar must not write tasks")
}

func (fake *fakeScheduledTasks) UpdateScheduledTaskFor(context.Context, string, string, dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error) {
	return nil, errors.New("sidebar must not write tasks")
}

func (fake *fakeScheduledTasks) CancelScheduledTaskFor(context.Context, string, string) error {
	return errors.New("sidebar must not write tasks")
}

// sidebarApp 在 fakeApp 之上补定时任务读端（快照里带会话身份：读面按会话取数）。
type sidebarApp struct {
	*fakeApp
	tasks *fakeScheduledTasks
}

func newSidebarApp() *sidebarApp {
	app := &sidebarApp{fakeApp: newFakeApp(), tasks: &fakeScheduledTasks{}}
	app.snapshot.Session.ID = "sess-view"
	return app
}

func (app *sidebarApp) deps() Dependencies {
	deps := app.fakeApp.deps()
	deps.ScheduledTasks = app.tasks
	return deps
}

// readySidebar 把模型带到"侧栏可见"的稳态：宽度 120 ≥ 116（堆叠档之前的中档，
// 单页轮换）且超过 90（列出现的下限）。
func readySidebar(t *testing.T, app *sidebarApp) Model {
	t.Helper()
	model := NewModel(app.deps())
	model.showLogo = false
	updated, _ := model.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	result, ok := updated.(Model)
	if !ok {
		t.Fatalf("Update 返回的不是 Model: %T", updated)
	}
	return result
}

// sidebarNow 执行命令并把结果送回模型（tea.Batch 逐条展开；定时器超时即放行）。
func sidebarNow(t *testing.T, model Model, command tea.Cmd) Model {
	t.Helper()
	if command == nil {
		return model
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- command() }()
	var message tea.Msg
	select {
	case message = <-done:
	case <-time.After(300 * time.Millisecond):
		return model
	}
	if batch, ok := message.(tea.BatchMsg); ok {
		for _, sub := range batch {
			model = sidebarNow(t, model, sub)
		}
		return model
	}
	if message == nil {
		return model
	}
	updated, _ := model.Update(message)
	result, ok := updated.(Model)
	if !ok {
		t.Fatalf("Update 返回的不是 Model: %T", updated)
	}
	return result
}

func scheduledTask(name string, enabled, running bool, lastStatus dto.ScheduleRunStatus, nextRun time.Time) dto.ScheduledTaskStatus {
	return dto.ScheduledTaskStatus{
		ID: "task-" + name, Name: name, Enabled: enabled, Running: running,
		LastStatus: lastStatus, NextRunAt: nextRun,
	}
}

// TestSidebarTaskPageReadReceiptLifecycle —— 任务页回执生命周期：排序（注意力层
// 降序 + 下次触发升序）、四态自述、错误清空、串会话丢弃。
func TestSidebarTaskPageReadReceiptLifecycle(t *testing.T) {
	next := time.Date(2026, 11, 11, 9, 0, 0, 0, time.Local)
	later := time.Date(2026, 11, 11, 18, 0, 0, 0, time.Local)
	app := newSidebarApp()
	app.tasks.results = [][]dto.ScheduledTaskStatus{{
		scheduledTask("夜备", true, false, dto.ScheduleRunOK, later),            // 空闲·晚
		scheduledTask("清缓存", true, true, dto.ScheduleRunUnknown, time.Time{}), // ⟳ 运行中
		scheduledTask("巡检", true, false, dto.ScheduleRunFailed, next),         // 🔔 失败·早
		scheduledTask("日报", false, false, dto.ScheduleRunOK, time.Time{}),     // ○ 停用
	}}
	model := readySidebar(t, app)

	if !model.sidebarShowsTasks() {
		t.Fatalf("侧栏默认应落在任务页（open=%v page=%q）", model.sidebarOpen, model.sidebarPage)
	}
	if model.sidebarTasksLoading {
		// 窗口事件触发过一次读取，把这份读数送回模型。
		updated, command := model.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		model = updated.(Model)
		model = sidebarNow(t, model, command)
	}

	view := model.View()
	if !strings.Contains(view, "◆ 任务 4") {
		t.Fatalf("任务节标题缺失: %q", model.sidebarView())
	}
	// 注意力排序：提请注意最上，运行中随后，空闲按下次触发升序、停用垫底。
	order := []string{"🔔 巡检", "⟳ 清缓存", "· 夜备", "· 日报"}
	positions := make([]int, len(order))
	for index, want := range order {
		positions[index] = strings.Index(view, want)
		if positions[index] < 0 {
			t.Fatalf("任务行 %q 缺失: %q", want, view)
		}
	}
	for index := 1; index < len(positions); index++ {
		if positions[index-1] > positions[index] {
			t.Fatalf("任务排序不符（%q 应在 %q 之前）: %q", order[index-1], order[index], view)
		}
	}
	if !strings.Contains(view, "停用") || !strings.Contains(view, "上次失败") {
		t.Fatalf("状态短语缺失（停用/上次失败）: %q", view)
	}
	if !strings.Contains(view, "下次 11-11 18:00") {
		t.Fatalf("下次触发时间缺失: %q", view)
	}

	// 读失败：错误清空列表，且区分"板子没答上"与"没有任务"。
	model = sidebarNow(t, model, fetchScheduledTasks(model.deps.ScheduledTasks, model.currentSessionID()))
	updated, _ := model.Update(sidebarTaskListMsg{sessionID: model.currentSessionID(), err: errors.New("hub 已断开")})
	model = updated.(Model)
	if model.sidebarTasksErr == "" || len(model.sidebarTasks) != 0 {
		t.Fatalf("读失败应清空列表并记错: err=%q tasks=%v", model.sidebarTasksErr, model.sidebarTasks)
	}
	if !strings.Contains(model.View(), "读取失败") {
		t.Fatalf("失败态文案缺失: %q", model.View())
	}

	// 别的会话发起的读数整条丢掉（不把别人的读数画到这一屏）。
	updated, _ = model.refreshSidebarActive()
	model = updated.(Model)
	if !model.sidebarTasksLoading {
		t.Fatal("刷新应先置 loading")
	}
	updated, _ = model.Update(sidebarTaskListMsg{sessionID: "sess-other", tasks: []dto.ScheduledTaskStatus{
		scheduledTask("别人的任务", true, true, dto.ScheduleRunUnknown, time.Time{}),
	}})
	model = updated.(Model)
	if !model.sidebarTasksLoading {
		t.Fatal("丢掉的读数不应把 loading 位清掉（那是别家会话的回执）")
	}
}

// TestSidebarKeyBoundaries —— 键位边界：F2 开合、Esc 关闭、Alt+N/Tab 切页且让位、
// 裸数字进输入框、窄终端不吞键。
func TestSidebarKeyBoundaries(t *testing.T) {
	app := newSidebarApp()
	model := readySidebar(t, app)

	// F2 折叠：主区恢复整宽，Esc/Tab 不再被侧栏吞。
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyF2})
	model = updated.(Model)
	if model.sidebarOpen || model.mainWidth() != model.width {
		t.Fatalf("F2 应折叠侧栏（open=%v mainWidth=%d width=%d）",
			model.sidebarOpen, model.mainWidth(), model.width)
	}
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyEsc})
	model = updated.(Model)
	if model.sidebarOpen {
		t.Fatal("折叠态下 Esc 不应被侧栏吞（也不应重新打开）")
	}
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyF2})
	model = updated.(Model)
	if !model.sidebarOpen {
		t.Fatal("F2 应再次展开侧栏")
	}

	// 展开态 Esc 关闭侧栏。
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyEsc})
	model = updated.(Model)
	if model.sidebarOpen {
		t.Fatal("展开态 Esc 应关闭侧栏")
	}
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyF2})
	model = updated.(Model)

	// Alt+1/2/3 跳页；Tab 轮换（suggMode 时让位给建议）。
	updated, _ = model.Update(altRuneKey('2'))
	model = updated.(Model)
	if model.sidebarPage != sidebarPageSubagents {
		t.Fatalf("Alt+2 应跳到子代理页, got %q", model.sidebarPage)
	}
	updated, _ = model.Update(altRuneKey('3'))
	model = updated.(Model)
	if model.sidebarPage != sidebarPageTeamwork {
		t.Fatalf("Alt+3 应跳到队友页, got %q", model.sidebarPage)
	}
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyTab})
	model = updated.(Model)
	if model.sidebarPage != sidebarPageTasks {
		t.Fatalf("Tab 应从队友页轮换回任务页, got %q", model.sidebarPage)
	}
	model.suggMode = true
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyTab})
	model = updated.(Model)
	if model.sidebarPage != sidebarPageTasks {
		t.Fatal("suggMode 下 Tab 必须让位给建议，侧栏不得轮换")
	}
	model.suggMode = false

	// 裸数字是输入框正文：侧栏开着也不能把它劫持成切页键。
	model.sidebarPage = sidebarPageTasks
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'1'}})
	model = updated.(Model)
	if model.sidebarPage != sidebarPageTasks {
		t.Fatal("裸数字 1 不得切页（composer 是常驻焦点）")
	}
	if got := model.textarea.Value(); !strings.Contains(got, "1") {
		t.Fatalf("裸数字应进输入框, got %q", got)
	}

	// 待批选择在前：侧栏什么都不认（Esc 不得关掉侧栏顶替审批出口）。
	model.snapshot.Interaction = &protocol.Interaction{ID: "ia-1", Title: "批准?"}
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyEsc})
	model = updated.(Model)
	if !model.sidebarOpen {
		t.Fatal("待批选择时 Esc 必须先归审批，侧栏不得关闭")
	}
	model.snapshot.Interaction = nil

	// 窄终端：侧栏整列隐藏，Esc 归输入（不吞）。
	updated, _ = model.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	model = updated.(Model)
	if model.sidebarVisible() {
		t.Fatal("宽度 60 时侧栏应整列隐藏")
	}
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyEsc})
	model = updated.(Model)
	if !model.sidebarOpen {
		t.Fatal("隐藏态下 Esc 不应被侧栏吞（开合位不该被隐藏列改写）")
	}
}

// TestSidebarSubagentPageReusesPanelReceipt —— 子代理页复用 Alt+S 面板的同一份
// 读面回执（model.subsessions），不开第二条读路；事件叫醒条件同时覆盖两侧。
func TestSidebarSubagentPageReusesPanelReceipt(t *testing.T) {
	app := newSubagentApp(contracthub.SubagentListResult{
		SessionID: "sess-parent",
		Subsessions: []contracthub.SubsessionSummary{
			subsession("impl-1", "impl", contracthub.SubsessionKindSubagent, 4242, "wi-m5",
				contracthub.SubsessionStateRunning, 2, time.Now()),
			subsession("test-1", "test", contracthub.SubsessionKindSubagent, 4243, "wi-m5",
				contracthub.SubsessionStateFailed, 3, time.Now()),
		},
	})
	model := NewModel(app.deps())
	model.showLogo = false
	model.subsessions = app.lister.results[len(app.lister.results)-1].Subsessions
	updated, _ := model.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	model = updated.(Model)
	updated, _ = model.Update(altRuneKey('2'))
	model = updated.(Model)

	view := model.sidebarView()
	if !strings.Contains(view, "⟳ impl") || !strings.Contains(view, "🔔 test") {
		t.Fatalf("子代理页应复用面板回执并按层画符号: %q", view)
	}
	if !strings.Contains(view, "失败") {
		t.Fatalf("状态短语缺失: %q", view)
	}
	// 事件叫醒条件：侧栏子代理页可见时也要重读（与 Alt+S 面板同一判据）。
	if command := model.subagentRefreshOnEvent(); command == nil {
		t.Fatal("侧栏子代理页可见时，事件应触发重读")
	}
	model.sidebarPage = sidebarPageTasks
	if command := model.subagentRefreshOnEvent(); command != nil {
		t.Fatal("侧栏不在子代理页时，事件不应触发子代理重读")
	}
}

// TestSidebarTeamPageAttentionTiers —— 队友页：成员与名下工作项的注意力聚合，
// 中断/卡点提请注意；无计划与无在编成员给明确空态。
func TestSidebarTeamPageAttentionTiers(t *testing.T) {
	app := newFakeApp()
	app.snapshot.Runtime.TeamworkBoard = &dto.TeamworkBoardView{
		TeamID: "team-1", Version: 3,
		Milestones: []dto.TeamworkMilestoneView{{ID: "m1"}},
		WorkItems: []dto.TeamworkWorkItemView{
			{ID: "wi-1", Milestone: "m1", Role: "impl", Name: "实现", Status: dto.TeamworkItemRunning, Interrupted: true},
			{ID: "wi-2", Milestone: "m1", Role: "impl", Name: "收尾", Status: dto.TeamworkItemDone, Gate: "review:等你裁决"},
		},
		Members: []dto.TeamworkMemberView{
			{Role: "impl", Status: "running", Queue: []string{"收尾"}},
			{Role: "idle-role", Status: "", Queue: nil},
		},
	}
	model := NewModel(app.deps())
	model.showLogo = false
	updated, _ := model.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	model = updated.(Model)
	updated, _ = model.Update(altRuneKey('3'))
	model = updated.(Model)

	view := model.View()
	if !strings.Contains(view, "🔔 impl") {
		t.Fatalf("impl 名下有中断项，应提请注意: %q", view)
	}
	if !strings.Contains(view, "队列 收尾") {
		t.Fatalf("队列应可见: %q", view)
	}
	if strings.Contains(view, "idle-role") {
		t.Fatal("无队列且无状态的成员不应逐行列出")
	}

	// 分层函数本身（与 Alt+T/GUI 词表同源的一处判据）。
	if got := attentionTierOf("failed"); got != attentionNeedsAttention {
		t.Fatalf("failed → %v, want 提请注意", got)
	}
	if got := attentionTierOf("running"); got != attentionRunning {
		t.Fatalf("running → %v, want 运行中", got)
	}
	if got := attentionTierOf("review"); got != attentionDone {
		t.Fatalf("review → %v, want 已完成", got)
	}
	if got := attentionTierOf("queued"); got != attentionIdle {
		t.Fatalf("queued → %v, want 空闲", got)
	}
	if got := attentionTierOf("随便什么"); got != attentionIdle {
		t.Fatalf("词表外状态 → %v, want 空闲（渲染层不猜）", got)
	}
	if got := attentionGatePrefix("review:等你裁决"); !got {
		t.Fatal("review 卡点应提请注意")
	}
	if got := attentionGatePrefix("job:running"); got {
		t.Fatal("job:running 是等待，不提请注意")
	}
	if got := teammateAttentionTier(dto.TeamworkMemberView{Role: "impl", Status: "free"},
		[]dto.TeamworkWorkItemView{{ID: "wi-2", Role: "impl", Status: dto.TeamworkItemDone}}); got != attentionDone {
		t.Fatalf("名下工作项 done → %v, want 已完成", got)
	}

	// 空计划：明确自述，不说成"没有队友"。
	model.snapshot.Runtime.TeamworkBoard = nil
	if !strings.Contains(model.View(), "没有团队计划") {
		t.Fatalf("空计划空态文案缺失: %q", model.View())
	}
}

// TestDriverClientScheduledTaskListProjection —— 驱动读面投影：预设会话解析 +
// 边缘端口缺失如实报错（不把"未装配"读成"没有任务"）。
func TestDriverClientScheduledTaskListProjection(t *testing.T) {
	tasksStub := &fakeScheduledTasks{results: [][]dto.ScheduledTaskStatus{{
		scheduledTask("巡检", true, false, dto.ScheduleRunOK, time.Now()),
	}}}
	client := NewDriverClient(DriverPortSet{
		ScheduledTasks: tasksStub,
	}, DriverOptions{SessionID: "session-a"})

	got, err := client.ListScheduledTasksFor(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "巡检" {
		t.Fatalf("schedule.list = %+v", got)
	}
	if len(tasksStub.sessionIDs) != 1 || tasksStub.sessionIDs[0] != "session-a" {
		t.Fatalf("会话键解析 = %v, want [session-a]", tasksStub.sessionIDs)
	}

	// 未装配：报"未装配"而不是空列表（两者在面板上是两种文案）。
	bare := NewDriverClient(DriverPortSet{}, DriverOptions{SessionID: "session-a"})
	if _, err := bare.ListScheduledTasksFor(context.Background(), ""); err == nil {
		t.Fatal("未装配的读端应报错，不是静默返回空表")
	}
}

// TestSidebarViewOnlyLayout —— 宽终端堆叠三节、中档单页；侧栏在屏上时主区收窄
// 且状态行/分隔线不再用全宽。
func TestSidebarViewOnlyLayout(t *testing.T) {
	app := newFakeApp()
	model := NewModel(app.deps())
	model.showLogo = false
	updated, _ := model.Update(tea.WindowSizeMsg{Width: 130, Height: 40})
	model = updated.(Model)

	if !model.sidebarStacked() {
		t.Fatal("宽度 130 应进入三节堆叠档")
	}
	view := model.View()
	for _, marker := range []string{"· 任务", "· 子代理", "· 队友"} {
		if !strings.Contains(view, marker) {
			t.Fatalf("堆叠档应同屏呈现三节（%s 缺失）", marker)
		}
	}
	// 主区收窄：整屏最宽行 > 主区宽（侧栏列在右侧）。
	width := lipgloss.Width(view)
	if width <= 130-sidebarWidth {
		t.Fatalf("视图宽度 %d 应大于主区宽 %d（侧栏列在右侧）", width, 130-sidebarWidth)
	}

	updated, _ = model.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	model = updated.(Model)
	if model.sidebarStacked() || !model.sidebarVisible() {
		t.Fatalf("宽度 100 应为单页轮换档（stacked=%v visible=%v）", model.sidebarStacked(), model.sidebarVisible())
	}
}
