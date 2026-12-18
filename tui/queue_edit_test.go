package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// queueFakeApp 是队列编辑面的 TUI 假实现：装配 fakeApp 同款端口，外加
// QueueEditor（顺序事实源在应用层，假实现只记录调用）。
type queueFakeApp struct {
	snapshot   protocol.Snapshot
	events     chan protocol.Event
	reorders   [][2]int
	recalled   int
	recallText string
	cancelled  string
	reorderErr error
	recallErr  error
}

func newQueueFakeApp(queue []string) *queueFakeApp {
	return &queueFakeApp{
		snapshot: protocol.Snapshot{
			Runtime: protocol.RuntimeState{Model: "model"},
			Chat:    protocol.ChatState{Running: true, RequestID: "chat-1", InputQueue: queue, QueuedCount: len(queue)},
		},
		events: make(chan protocol.Event, 256),
	}
}

func (app *queueFakeApp) Snapshot(context.Context) (protocol.Snapshot, error) {
	return app.snapshot, nil
}
func (app *queueFakeApp) Subscribe(buffer int) <-chan protocol.Event { return app.events }
func (app *queueFakeApp) SubscribeSession(sessionID string, buffer int) (<-chan protocol.Event, error) {
	return app.events, nil
}
func (*queueFakeApp) AckEvents(string, uint64)             {}
func (*queueFakeApp) Submit(context.Context, string) error { return nil }
func (app *queueFakeApp) CancelChat(_ context.Context, id string) (bool, error) {
	app.cancelled = id
	return true, nil
}
func (*queueFakeApp) Suggestions(context.Context, string) ([]dto.Suggestion, error) {
	return nil, nil
}
func (*queueFakeApp) Resolve(context.Context, string, string) error     { return nil }
func (*queueFakeApp) SwitchEffort(context.Context, string) error        { return nil }
func (*queueFakeApp) SetFullAccess(context.Context, bool) (bool, error) { return true, nil }
func (*queueFakeApp) SetPermissionProfile(context.Context, string) (string, error) {
	return "", nil
}
func (*queueFakeApp) SetAllowDesktop(context.Context, bool) (bool, error)       { return false, nil }
func (*queueFakeApp) SetAllowNet(context.Context, bool) (bool, error)           { return false, nil }
func (*queueFakeApp) SetReasoningEffort(context.Context, string) error          { return nil }
func (*queueFakeApp) SetLoopLimit(context.Context, int) error                   { return nil }
func (*queueFakeApp) SetSessionReleaseWindow(context.Context, int) (int, error) { return 0, nil }
func (*queueFakeApp) SessionReleaseWindow(context.Context) int                  { return 0 }
func (*queueFakeApp) SwitchPlugin(context.Context, string) error                { return nil }
func (*queueFakeApp) ReloadPlugins(context.Context) error                       { return nil }
func (*queueFakeApp) ReadPluginDocument(context.Context, string, string, string) (dto.PluginDocument, error) {
	return dto.PluginDocument{}, nil
}
func (*queueFakeApp) LoadMoreHistory(context.Context, int) error { return nil }
func (*queueFakeApp) LoadLatestHistory(context.Context) error    { return nil }
func (app *queueFakeApp) ReorderQueuedInput(_ context.Context, _ string, from, to int) error {
	app.reorders = append(app.reorders, [2]int{from, to})
	return app.reorderErr
}
func (app *queueFakeApp) RecallQueuedInput(_ context.Context, _ string, index int) (string, error) {
	app.recalled = index
	return app.recallText, app.recallErr
}
func (*queueFakeApp) QueueCommit(context.Context, string, []protocol.QueueCommitItem) (protocol.QueueCommitReceipt, error) {
	return protocol.QueueCommitReceipt{}, nil
}

// 编译期断言：假实现满足 TUI 装配的队列编辑面端口。
var _ QueueEditor = (*queueFakeApp)(nil)

// deps 装配本假实现的端口：队列编辑面在这里，工具记录读面刻意留 nil。
func (app *queueFakeApp) deps() Dependencies {
	return Dependencies{
		Snapshot:    app,
		Events:      app,
		Submission:  app,
		Completion:  app,
		Interaction: app,
		Lifecycle:   app,
		Effort:      app,
		History:     app,
		Queue:       app,
	}
}

func altKey(r rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}, Alt: true}
}

// TestQueueFocusReorderRoutesThroughApplication Alt+Q 进入队列焦点，Shift+↓
// 调换顺序：顺序事实源在应用层（TUI 不本地重排），选中行跟随被移动的条目。
func TestQueueFocusReorderRoutesThroughApplication(t *testing.T) {
	app := newQueueFakeApp([]string{"one", "two"})
	model := NewModel(app.deps())
	model.showLogo = false

	updated, _ := model.handleKey(altKey('q'))
	model = updated.(Model)
	if !model.queueFocus || model.queueSel != 0 {
		t.Fatalf("Alt+Q focus = %v sel = %d, want true/0", model.queueFocus, model.queueSel)
	}

	updated, _ = model.handleKey(tea.KeyMsg{Type: tea.KeyShiftDown})
	model = updated.(Model)
	if len(app.reorders) != 1 || app.reorders[0] != [2]int{0, 1} {
		t.Fatalf("reorder calls = %v, want [[0 1]]", app.reorders)
	}
	if model.queueSel != 1 {
		t.Fatalf("selection after reorder = %d, want 1", model.queueSel)
	}

	// 边界：末行再下移不发命令（不产生越界调用）。
	updated, _ = model.handleKey(tea.KeyMsg{Type: tea.KeyShiftDown})
	model = updated.(Model)
	if len(app.reorders) != 1 {
		t.Fatalf("boundary Shift+Down must not call the application: %v", app.reorders)
	}
}

// TestQueueFocusRecallWritesComposer Alt+R 撤回选中项：原文进输入框（不覆盖
// 已有草稿），焦点交回文本输入。
func TestQueueFocusRecallWritesComposer(t *testing.T) {
	app := newQueueFakeApp([]string{"one", "two"})
	app.recallText = "two"
	model := NewModel(app.deps())
	model.showLogo = false
	model.textarea.SetValue("draft")

	updated, _ := model.handleKey(altKey('q'))
	model = updated.(Model)
	updated, _ = model.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	model = updated.(Model)
	updated, _ = model.handleKey(altKey('r'))
	model = updated.(Model)

	if app.recalled != 1 {
		t.Fatalf("recalled index = %d, want 1", app.recalled)
	}
	if model.queueFocus {
		t.Fatal("recall must leave queue focus")
	}
	if got := model.textarea.Value(); got != "draft\ntwo" {
		t.Fatalf("composer after recall = %q, want %q", got, "draft\ntwo")
	}
}

// TestQueueFocusDoesNotSwallowGlobalKeys 队列焦点不吞全局键：Ctrl+C 仍是停止
// 当前回合，Esc 退出焦点。
func TestQueueFocusDoesNotSwallowGlobalKeys(t *testing.T) {
	app := newQueueFakeApp([]string{"one", "two"})
	model := NewModel(app.deps())
	model.showLogo = false

	updated, _ := model.handleKey(altKey('q'))
	model = updated.(Model)
	updated, _ = model.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	model = updated.(Model)
	if model.queueFocus {
		t.Fatal("Esc must leave queue focus")
	}

	updated, _ = model.handleKey(altKey('q'))
	model = updated.(Model)
	updated, _ = model.handleKey(tea.KeyMsg{Type: tea.KeyCtrlC})
	model = updated.(Model)
	if app.cancelled != "chat-1" {
		t.Fatalf("cancelled = %q, want chat-1", app.cancelled)
	}
	if model.queueFocus {
		t.Fatal("Ctrl+C must leave queue focus")
	}
}

// TestQueueFocusRejectedWhenQueueEmpty 没有排队输入时不进入焦点，给明确提示。
func TestQueueFocusRejectedWhenQueueEmpty(t *testing.T) {
	app := newQueueFakeApp(nil)
	model := NewModel(app.deps())
	model.showLogo = false

	updated, _ := model.handleKey(altKey('q'))
	model = updated.(Model)
	if model.queueFocus {
		t.Fatal("empty queue must not enter focus")
	}
	if model.uiError == "" {
		t.Fatal("empty queue must surface a hint")
	}
}

// TestRenderQueueHighlightsSelection 队列焦点下选中行高亮 + 快捷键提示；
// 只读态（未聚焦）不出现选择标记。
func TestRenderQueueHighlightsSelection(t *testing.T) {
	app := newQueueFakeApp([]string{"one", "two"})
	model := NewModel(app.deps())
	model.showLogo = false

	readOnly := model.renderQueue()
	if !strings.Contains(readOnly, "queue:") || !strings.Contains(readOnly, "1. one") {
		t.Fatalf("read-only queue = %q", readOnly)
	}
	if strings.Contains(readOnly, "▸") {
		t.Fatalf("read-only queue must not render a selection marker: %q", readOnly)
	}

	model.queueFocus = true
	model.queueSel = 1
	focused := model.renderQueue()
	if !strings.Contains(focused, "▸ 2. two") {
		t.Fatalf("focused queue must highlight the selected row: %q", focused)
	}
	if !strings.Contains(focused, "Alt+R 撤回") {
		t.Fatalf("focused queue must advertise the queue shortcuts: %q", focused)
	}
}

// TestRenderQueueCapsAtTenEntries T2：renderQueue 对 25 条排队，渲染 ≤ 12 行
// （标题 + 10 条 + "另有 N 条"）。全量遍历曾把帧底（输入框 + 快捷栏）冲出屏幕。
func TestRenderQueueCapsAtTenEntries(t *testing.T) {
	queue := make([]string, 25)
	for i := range queue {
		queue[i] = fmt.Sprintf("条目 %d", i+1)
	}
	app := newQueueFakeApp(queue)
	model := NewModel(app.deps())
	model.showLogo = false

	got := renderedLines(model.renderQueue())
	if got > 12 {
		t.Fatalf("renderQueue 渲染 %d 行 > 上限 12 行（25 条排队全量展开冲掉输入框）", got)
	}
	if !strings.Contains(model.renderQueue(), "另有 15 条未列出") {
		t.Fatalf("封顶后必须提示被折叠的条数：\n%s", model.renderQueue())
	}
}

// TestRenderQueueFollowsSelectionInFocus 队列焦点下渲染窗口跟随选中行：
// 封顶后 ↑↓ 仍可达任意一条，选中行必须可见（不许出现"选了但看不见"）。
func TestRenderQueueFollowsSelectionInFocus(t *testing.T) {
	queue := make([]string, 25)
	for i := range queue {
		queue[i] = fmt.Sprintf("条目 %d", i+1)
	}
	app := newQueueFakeApp(queue)
	model := NewModel(app.deps())
	model.showLogo = false
	model.queueFocus = true
	model.queueSel = 24

	got := model.renderQueue()
	if !strings.Contains(got, "▸ 25. 条目 25") {
		t.Fatalf("焦点下选中行必须可见：\n%s", got)
	}
	if renderedLines(got) > 12 {
		t.Fatalf("焦点态渲染 %d 行 > 上限 12 行", renderedLines(got))
	}
}
