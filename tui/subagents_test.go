package tui

// subagents_test.go — 子代理读面（Alt+S）的验收。
//
// 口径（与 `tui/subagents.go` 的注释一一对应）：
//   - 列表格**全部**取自 `contract/hub.SubsessionSummary`（身份六格 + state + seq），
//     不自造字段：测试逐格断言，少一格就是"自造"的开始；
//   - 详情就是选中那一行的摘要（state / seq / updated_at）——**不走**已砍的
//     `host.query{op:"subagent.detail"}`，所以这里也没有第二条读端可注入；
//   - 进度是推的、视图是拉的：板上摘要变了（seq/state 前进），面板再读一次就跟上；
//   - 空列表（`Subsessions == []`）是常态，必须给明确空态文案，不留空白面板；
//   - 没装配读端时说的是"未装配"，与"这个会话没有子代理"是两句话。

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// fakeSubagents 是一份可控的驱动读端：按调用次序交回预备好的回执。
//
// 最后一个回执会被重复交出（"板上的摘要没变"就是再读到同一份）。
type fakeSubagents struct {
	results    []contracthub.SubagentListResult
	err        error
	calls      int
	sessionIDs []string
}

func (fake *fakeSubagents) SubagentList(_ context.Context, sessionID string) (contracthub.SubagentListResult, error) {
	fake.sessionIDs = append(fake.sessionIDs, sessionID)
	index := fake.calls
	if index >= len(fake.results) {
		index = len(fake.results) - 1
	}
	fake.calls++
	if fake.err != nil {
		return contracthub.SubagentListResult{}, fake.err
	}
	return fake.results[index], nil
}

// subagentApp 在 fakeApp 之上补子代理读端（快照里带会话身份：读面按会话取数）。
type subagentApp struct {
	*fakeApp
	lister *fakeSubagents
}

func newSubagentApp(results ...contracthub.SubagentListResult) *subagentApp {
	app := &subagentApp{fakeApp: newFakeApp(), lister: &fakeSubagents{results: results}}
	app.snapshot.Session.ID = "sess-parent"
	return app
}

func (app *subagentApp) deps() Dependencies {
	deps := app.fakeApp.deps()
	deps.Subagents = app.lister
	return deps
}

// subsession 造一条摘要：身份六格 + state/seq/updated_at 都给具体值。
// `updatedAt` 走 `*time.Time`（nil = 键不落），所以这里显式取址——夹具不许用
// 零值冒充"没有更新过"，那正是这次改指针要消掉的那种混同。
func subsession(subID, role, kind string, pid int, workItem, state string, seq uint64, updatedAt time.Time) contracthub.SubsessionSummary {
	return contracthub.SubsessionSummary{
		SubsessionIdentity: contracthub.SubsessionIdentity{
			SubID: subID, PID: pid, Role: role, Kind: kind, WorkItemID: workItem,
		},
		State: state, Seq: seq, UpdatedAt: &updatedAt,
	}
}

// openSubagentPanel 打开面板并把这一拍读到的回执喂回模型。
func openSubagentPanel(t *testing.T, model Model) Model {
	t.Helper()
	model, command := press(t, model, altRuneKey('s'))
	if model.panel != panelSubagents {
		t.Fatalf("Alt+S 打开的面板 = %q, want %q", model.panel, panelSubagents)
	}
	return deliverSubagentCommands(t, model, command)
}

// deliverSubagentCommands 执行命令并把结果送回模型。
//
// 面板打开时排的是 `tea.Batch(读一次, 刷新节拍)`：读一次立刻有结果，节拍要等 3s，
// 因此定时器类命令超时即放行（它不是这一拍要断言的东西）。
func deliverSubagentCommands(t *testing.T, model Model, command tea.Cmd) Model {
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
			model = deliverSubagentCommands(t, model, sub)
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

// TestSubagentPanelListsEverySummaryField —— 列表：身份 + state + seq 逐格可见。
func TestSubagentPanelListsEverySummaryField(t *testing.T) {
	updatedAt := time.Date(2026, 11, 9, 21, 4, 0, 0, time.UTC)
	app := newSubagentApp(contracthub.SubagentListResult{
		SessionID: "sess-parent",
		Subsessions: []contracthub.SubsessionSummary{
			subsession("impl-1", "impl", contracthub.SubsessionKindSubagent, 4242, "wi-m3-front",
				contracthub.SubsessionStateRunning, 2, updatedAt),
			subsession("arch-1", "arch", contracthub.SubsessionKindTeammate, 4243, "wi-m3-list",
				contracthub.SubsessionStateDone, 6, updatedAt.Add(time.Minute)),
		},
	})
	model := NewModel(app.deps())
	model.showLogo = false
	model.width, model.height = 160, 40

	model = openSubagentPanel(t, model)
	panel := model.renderPanel()
	// 渲染后的可见文本（交付说明里贴的就是这一段）。
	t.Logf("子代理面板可见文本（两份摘要）：\n%s", panel)

	for _, want := range []string{
		// 表头：会话 + 计数（running/queued/done/failed 各一格）
		"子代理", "sess-parent", "2 个", "跑 1/排 0/完 1/败 0",
		// 第一行：身份六格 + state + seq
		"impl-1", "impl", "subagent", "4242", "wi-m3-front", "运行", "seq 2",
		// 第二行同理（kind 换成 teammate）
		"arch-1", "arch", "teammate", "4243", "wi-m3-list", "完成", "seq 6",
	} {
		if !strings.Contains(panel, want) {
			t.Fatalf("面板缺少 %q：\n%s", want, panel)
		}
	}
	// 读面按会话取数：读的就是快照里的视图会话。
	if len(app.lister.sessionIDs) == 0 || app.lister.sessionIDs[0] != "sess-parent" {
		t.Fatalf("读面会话键 = %v, want sess-parent", app.lister.sessionIDs)
	}
}

// TestSubagentPanelDetailFollowsSelection —— 详情：选中那一行的 state/seq/updated_at。
func TestSubagentPanelDetailFollowsSelection(t *testing.T) {
	earlier := time.Date(2026, 11, 9, 8, 30, 0, 0, time.UTC)
	later := time.Date(2026, 11, 9, 9, 45, 0, 0, time.UTC)
	app := newSubagentApp(contracthub.SubagentListResult{
		SessionID: "sess-parent",
		Subsessions: []contracthub.SubsessionSummary{
			subsession("impl-1", "impl", contracthub.SubsessionKindSubagent, 4242, "wi-m3-front",
				contracthub.SubsessionStateRunning, 2, earlier),
			subsession("arch-1", "arch", contracthub.SubsessionKindTeammate, 4243, "wi-m3-list",
				contracthub.SubsessionStateFailed, 9, later),
		},
	})
	model := NewModel(app.deps())
	model.showLogo = false
	model.width, model.height = 160, 40
	model = openSubagentPanel(t, model)

	first := model.renderPanel()
	if !strings.Contains(first, "详情 impl-1") || !strings.Contains(first, "seq 2") ||
		!strings.Contains(first, earlier.Local().Format("01-02 15:04")) {
		t.Fatalf("默认详情不是第一条的摘要：\n%s", first)
	}

	// ↓ 选中下一条：详情换成它的 state/seq/updated_at（同一份摘要，不另开读端）。
	model, _ = press(t, model, tea.KeyMsg{Type: tea.KeyDown})
	second := model.renderPanel()
	if !strings.Contains(second, "详情 arch-1") || !strings.Contains(second, "失败") ||
		!strings.Contains(second, "seq 9") || !strings.Contains(second, later.Local().Format("01-02 15:04")) {
		t.Fatalf("选中第二行后详情没跟上：\n%s", second)
	}
	// 选中行只在列表内循环，越界被钳住。
	model, _ = press(t, model, tea.KeyMsg{Type: tea.KeyDown})
	if model.subsessSel != 1 {
		t.Fatalf("选中行越界没被钳住：%d", model.subsessSel)
	}
}

// TestSubagentPanelRefreshesWhenProjectionAdvances —— state/seq 前进时面板跟着刷。
func TestSubagentPanelRefreshesWhenProjectionAdvances(t *testing.T) {
	app := newSubagentApp(
		// 第一次读：还在跑，seq 2
		contracthub.SubagentListResult{SessionID: "sess-parent", Subsessions: []contracthub.SubsessionSummary{
			subsession("impl-1", "impl", contracthub.SubsessionKindSubagent, 4242, "wi-m3-front",
				contracthub.SubsessionStateRunning, 2, time.Date(2026, 11, 9, 21, 0, 0, 0, time.UTC)),
		}},
		// 板上摘要前进之后：完成，seq 7
		contracthub.SubagentListResult{SessionID: "sess-parent", Subsessions: []contracthub.SubsessionSummary{
			subsession("impl-1", "impl", contracthub.SubsessionKindSubagent, 4242, "wi-m3-front",
				contracthub.SubsessionStateDone, 7, time.Date(2026, 11, 9, 21, 5, 0, 0, time.UTC)),
		}},
	)
	model := NewModel(app.deps())
	model.showLogo = false
	model.width, model.height = 160, 40
	model = openSubagentPanel(t, model)

	if panel := model.renderPanel(); !strings.Contains(panel, "运行") || !strings.Contains(panel, "seq 2") {
		t.Fatalf("首读不是 running/seq 2：\n%s", panel)
	}

	// 一条事件到达 = "叫醒"：面板重新读一次板上那份摘要（视图不自己累加 seq）。
	updated, command := model.Update(applicationEventMsg{event: protocol.Event{Kind: protocol.EventSnapshotChanged}})
	model, ok := updated.(Model)
	if !ok {
		t.Fatalf("Update 返回的不是 Model: %T", updated)
	}
	if command == nil {
		t.Fatal("事件到达后面板应当重读一次（读面是拉）")
	}
	model = deliverSubagentCommands(t, model, command)

	panel := model.renderPanel()
	for _, want := range []string{"完成", "seq 7", "跑 0/排 0/完 1/败 0"} {
		if !strings.Contains(panel, want) {
			t.Fatalf("摘要前进后面板没跟上 %q：\n%s", want, panel)
		}
	}
	if strings.Contains(panel, "seq 2") {
		t.Fatalf("面板还在显示旧的 seq：\n%s", panel)
	}
	if app.lister.calls < 2 {
		t.Fatalf("只读了 %d 次，事件之后必须再读一次", app.lister.calls)
	}
}

// TestSubagentPanelEmptyStateIsExplicit —— `Subsessions == []` 是常态：给文案，不留空白。
func TestSubagentPanelEmptyStateIsExplicit(t *testing.T) {
	app := newSubagentApp(contracthub.SubagentListResult{SessionID: "sess-parent", Subsessions: []contracthub.SubsessionSummary{}})
	model := NewModel(app.deps())
	model.showLogo = false
	model.width, model.height = 120, 40
	model = openSubagentPanel(t, model)

	panel := model.renderPanel()
	// 渲染后的可见文本（空态那一行，交付说明里贴的就是它）。
	t.Logf("子代理面板可见文本（空态）：\n%s", panel)
	if !strings.Contains(panel, "名下没有子代理") || !strings.Contains(panel, "sess-parent") {
		t.Fatalf("空态文案不明确：\n%s", panel)
	}
	// 空态不是"未装配"：两句话必须分得开（前者是事实，后者是装配缺口）。
	if strings.Contains(panel, "未装配") {
		t.Fatalf("空列表被说成未装配：\n%s", panel)
	}
	// 面板高度与渲染行数一致（convHeight 依赖它）。
	if model.panelHeight() != len(model.panelLines()) {
		t.Fatalf("面板高度 %d 与行数 %d 不一致", model.panelHeight(), len(model.panelLines()))
	}
}

// TestSubagentPanelSaysUnwiredNotBlank —— 没装配读端：说的是"未装配"，且不排任何命令。
func TestSubagentPanelSaysUnwiredNotBlank(t *testing.T) {
	app := newFakeApp()
	app.snapshot.Session.ID = "sess-parent"
	model := NewModel(app.deps())
	model.showLogo = false
	model.width, model.height = 120, 40

	model, command := press(t, model, altRuneKey('s'))
	if command != nil {
		t.Fatal("未装配读端时不该排任何命令（没有读端就没有等结果这回事）")
	}
	panel := model.renderPanel()
	if !strings.Contains(panel, "未装配") || !strings.Contains(panel, "execution.subagent_list") {
		t.Fatalf("未装配面板没说清缺口：\n%s", panel)
	}
}

// TestSubagentPanelSurfacesReadFailure —— 读失败不是"没有子代理"：错误原文要可见。
func TestSubagentPanelSurfacesReadFailure(t *testing.T) {
	app := newSubagentApp(contracthub.SubagentListResult{})
	app.lister.err = context.DeadlineExceeded
	model := NewModel(app.deps())
	model.showLogo = false
	model.width, model.height = 140, 40
	model = openSubagentPanel(t, model)

	panel := model.renderPanel()
	if !strings.Contains(panel, "读取失败") || !strings.Contains(panel, "deadline exceeded") {
		t.Fatalf("读失败必须显示错误原文：\n%s", panel)
	}
	if strings.Contains(panel, "名下没有子代理") {
		t.Fatalf("读失败被画成空态：\n%s", panel)
	}
}

// TestSubagentPanelDropsResultFromAnotherSession —— 会话切换后旧读数不许画到新会话上。
func TestSubagentPanelDropsResultFromAnotherSession(t *testing.T) {
	app := newSubagentApp(contracthub.SubagentListResult{
		SessionID: "sess-parent",
		Subsessions: []contracthub.SubsessionSummary{
			subsession("impl-1", "impl", contracthub.SubsessionKindSubagent, 4242, "wi-m3-front",
				contracthub.SubsessionStateRunning, 2, time.Now()),
		},
	})
	model := NewModel(app.deps())
	model.showLogo = false
	model.width, model.height = 140, 40

	// 结果回来之前视图已经切到别的会话：这份读数属于上一个会话，丢掉。
	model.panel = panelSubagents
	model = model.applySubagentList(subagentListMsg{
		sessionID: "sess-other",
		result: contracthub.SubagentListResult{SessionID: "sess-other", Subsessions: []contracthub.SubsessionSummary{
			subsession("ghost-1", "impl", contracthub.SubsessionKindSubagent, 1, "wi-x",
				contracthub.SubsessionStateRunning, 1, time.Now()),
		}},
	})
	if len(model.subsessions) != 0 {
		t.Fatalf("别的会话的子代理被画到这一屏：%+v", model.subsessions)
	}
	if panel := model.renderPanel(); strings.Contains(panel, "ghost-1") {
		t.Fatalf("串会话的行进了面板：\n%s", panel)
	}
}
