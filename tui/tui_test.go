package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

type fakeApp struct {
	snapshot protocol.Snapshot
	// events 是事件源：假实现不经过 EventHub（M4 起 tui 包不再 import
	// kernel/event），直接持有事件通道，测试往里塞 protocol.Event 即可。
	events       chan protocol.Event
	submitted    string
	resolved     string
	cancelled    string
	loadLimit    int
	loadedLatest bool
	submitErr    error
}

func newFakeApp() *fakeApp {
	return &fakeApp{
		snapshot: protocol.Snapshot{Runtime: protocol.RuntimeState{Model: "model"}},
		events:   make(chan protocol.Event, 256),
	}
}
func (app *fakeApp) Snapshot(context.Context) (protocol.Snapshot, error) { return app.snapshot, nil }
func (app *fakeApp) Subscribe(buffer int) <-chan protocol.Event          { return app.events }
func (app *fakeApp) SubscribeSession(sessionID string, buffer int) (<-chan protocol.Event, error) {
	return app.events, nil
}
func (*fakeApp) AckEvents(string, uint64) {}
func (app *fakeApp) Submit(_ context.Context, input string) error {
	app.submitted = input
	return app.submitErr
}
func (app *fakeApp) CancelChat(_ context.Context, id string) (bool, error) {
	app.cancelled = id
	return true, nil
}
func (*fakeApp) Suggestions(context.Context, string) ([]dto.Suggestion, error) {
	return []dto.Suggestion{{Text: "help", Kind: "command"}}, nil
}
func (app *fakeApp) Resolve(_ context.Context, id, option string) error {
	app.resolved = id + ":" + option
	return nil
}
func (*fakeApp) SwitchEffort(context.Context, string) error { return nil }

// 策略旋钮的其余格子：`Effort` 端口取的是整张 `port.Switches`（一个概念一处声明），
// TUI 只按 SwitchEffort 那一个键，其余给无副作用默认值。
func (*fakeApp) SetFullAccess(context.Context, bool) (bool, error) { return true, nil }
func (*fakeApp) SetPermissionProfile(context.Context, string) (string, error) {
	return "", nil
}
func (*fakeApp) SetAllowDesktop(context.Context, bool) (bool, error)       { return false, nil }
func (*fakeApp) SetAllowNet(context.Context, bool) (bool, error)           { return false, nil }
func (*fakeApp) SetReasoningEffort(context.Context, string) error          { return nil }
func (*fakeApp) SetLoopLimit(context.Context, int) error                   { return nil }
func (*fakeApp) SetSessionReleaseWindow(context.Context, int) (int, error) { return 0, nil }
func (*fakeApp) SessionReleaseWindow(context.Context) int                  { return 0 }
func (*fakeApp) SwitchPlugin(context.Context, string) error                { return nil }
func (*fakeApp) ReloadPlugins(context.Context) error                       { return nil }
func (*fakeApp) ReadPluginDocument(context.Context, string, string, string) (dto.PluginDocument, error) {
	return dto.PluginDocument{}, nil
}
func (app *fakeApp) LoadMoreHistory(_ context.Context, limit int) error {
	app.loadLimit = limit
	return nil
}
func (app *fakeApp) LoadLatestHistory(_ context.Context) error {
	app.loadedLatest = true
	return nil
}

// deps 装配本假实现真正提供的端口。队列编辑与工具记录读面刻意留 nil：
// 假实现没有这两条能力，与迁移前「类型断言失败即退场」的形状一致。
func (app *fakeApp) deps() Dependencies {
	return Dependencies{
		Snapshot:    app,
		Events:      app,
		Submission:  app,
		Completion:  app,
		Interaction: app,
		Lifecycle:   app,
		Effort:      app,
		History:     app,
	}
}

// TestStatusBarShowsCrossSessionPendingApprovalCount E：TUI 最小承载面 =
// 状态行跨会话待批计数 + 待批会话提示行（目录行数据源，非单格神谕）。
func TestStatusBarShowsCrossSessionPendingApprovalCount(t *testing.T) {
	app := newFakeApp()
	app.snapshot.Sessions = []protocol.SessionInfo{
		{ID: "sess-awaiting-long-1", Status: protocol.SessionStatusAwaitingApproval, ApprovalCount: 2},
		{ID: "sess-idle", Status: protocol.SessionStatusIdle},
	}
	model := NewModel(app.deps())
	model.showLogo = false

	bar := model.renderStatusBar()
	if !strings.Contains(bar, "待批:2") {
		t.Fatalf("status bar missing cross-session pending count: %q", bar)
	}
	panel := model.renderPendingApprovals()
	if !strings.Contains(panel, "待审批 2 项") {
		t.Fatalf("pending panel missing count: %q", panel)
	}
	shortID := "sess-awaiting-long-1"
	if len(shortID) > 8 {
		shortID = shortID[len(shortID)-8:]
	}
	if !strings.Contains(panel, shortID) {
		t.Fatalf("pending panel missing short id %q: %q", shortID, panel)
	}
	// idle 会话不进入计数面。
	model.snapshot.Sessions = []protocol.SessionInfo{{ID: "sess-idle", Status: protocol.SessionStatusIdle}}
	if got := model.pendingApprovalCount(); got != 0 {
		t.Fatalf("pending count for idle-only directory = %d, want 0", got)
	}
}

func TestEnterSubmitsRawInput(t *testing.T) {
	app := newFakeApp()
	model := NewModel(app.deps())
	model.showLogo = false
	model.textarea.SetValue("hello")
	updated, command := model.handleEnter()
	if command == nil {
		t.Fatal("expected submit command")
	}
	_ = updated
	message := command()
	result, ok := message.(submitResultMsg)
	if !ok || result.err != nil {
		t.Fatalf("unexpected result %#v", message)
	}
	if app.submitted != "hello" {
		t.Fatalf("submitted %q", app.submitted)
	}
}

func TestInteractionKeyResolvesThroughApplication(t *testing.T) {
	app := newFakeApp()
	app.snapshot.Interaction = &protocol.Interaction{ID: "account-1", Options: []protocol.InteractionOption{{ID: "primary", Label: "Primary"}}}
	model := NewModel(app.deps())
	model.snapshot = app.snapshot
	_, command := model.handleInteractionKey(tea.KeyMsg{Type: tea.KeyEnter})
	if command == nil {
		t.Fatal("expected resolve command")
	}
	command()
	if app.resolved != "account-1:primary" {
		t.Fatalf("resolved %q", app.resolved)
	}
}

func TestCtrlCCancelsActiveChat(t *testing.T) {
	app := newFakeApp()
	app.snapshot.Chat = protocol.ChatState{Running: true, RequestID: "chat-1"}
	model := NewModel(app.deps())
	model.snapshot = app.snapshot
	model.handleKey(tea.KeyMsg{Type: tea.KeyCtrlC})
	if app.cancelled != "chat-1" {
		t.Fatalf("cancelled %q", app.cancelled)
	}
}

func TestPlanNodeLifecycleIconsAreDefined(t *testing.T) {
	for _, status := range []protocol.NodeStatus{
		protocol.NodeQueued,
		protocol.NodeCanceled,
		protocol.NodePanicked,
	} {
		if planNodeIcon(status) == "?" {
			t.Fatalf("missing icon for %q", status)
		}
	}
}

func TestFoldedPasteSubmitsOriginalContent(t *testing.T) {
	app := newFakeApp()
	model := NewModel(app.deps())
	model.showLogo = false
	original := "first\nsecond\nthird"
	model.foldPaste("", original)
	if model.pasteBuffer != original || !strings.HasPrefix(model.textarea.Value(), "[Pasted text #1") {
		t.Fatalf("paste was not folded: value=%q buffer=%q", model.textarea.Value(), model.pasteBuffer)
	}
	updated, command := model.handleEnter()
	if command == nil {
		t.Fatal("expected submit command")
	}
	command()
	if app.submitted != original {
		t.Fatalf("submitted %q, want original paste", app.submitted)
	}
	if updated.(Model).pasteBuffer != "" {
		t.Fatal("paste buffer was not cleared after submit")
	}
}

func TestCheckPasteFoldsLongSingleLine(t *testing.T) {
	model := NewModel(newFakeApp().deps())
	model.textarea.SetValue(strings.Repeat("x", maxPasteChars))
	if !model.checkPaste() {
		t.Fatal("expected long input to be folded")
	}
	if len(model.pasteBuffer) != maxPasteChars || !strings.Contains(model.textarea.Value(), "+1 lines") {
		t.Fatalf("folded paste state = %q, %d", model.textarea.Value(), len(model.pasteBuffer))
	}
}

func TestEditingPastePlaceholderClearsHiddenBuffer(t *testing.T) {
	model := NewModel(newFakeApp().deps())
	model.pasteBuffer = "secret pasted content"
	model.textarea.SetValue("edited")
	model.afterInput()
	if model.pasteBuffer != "" {
		t.Fatal("edited placeholder retained stale paste content")
	}
}

func TestInputHistoryRestoresDraft(t *testing.T) {
	model := NewModel(newFakeApp().deps())
	model.inputHist = []string{"one", "two"}
	model.textarea.SetValue("draft")

	updated, _ := model.handleKey(tea.KeyMsg{Type: tea.KeyUp})
	model = updated.(Model)
	if got := model.textarea.Value(); got != "two" {
		t.Fatalf("first history value = %q", got)
	}
	updated, _ = model.handleKey(tea.KeyMsg{Type: tea.KeyUp})
	model = updated.(Model)
	if got := model.textarea.Value(); got != "one" {
		t.Fatalf("second history value = %q", got)
	}
	updated, _ = model.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	model = updated.(Model)
	updated, _ = model.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	model = updated.(Model)
	if got := model.textarea.Value(); got != "draft" || model.histIdx != -1 {
		t.Fatalf("draft restore = %q, histIdx=%d", got, model.histIdx)
	}
}

func TestSuggestionNavigationAndAcceptance(t *testing.T) {
	model := NewModel(newFakeApp().deps())
	model.textarea.SetValue("/")
	model.afterInput()
	if !model.suggMode {
		t.Fatal("suggestion mode did not activate")
	}
	updated, _ := model.handleKey(tea.KeyMsg{Type: tea.KeyTab})
	model = updated.(Model)
	if got := model.textarea.Value(); got != "/help " || model.suggMode {
		t.Fatalf("accepted suggestion = %q, mode=%v", got, model.suggMode)
	}
}

// TestSigilPrefixesDriveSuggestionMode 钉住四个输入前缀在 TUI 侧的同一口径：
// `/` `#` `$` `@` 都进 suggMode（前缀表的事实源在 application，TUI 不自持一份），
// 且接受建议时把**原来的**前缀写回（`$review` 不会被写成 `/review`）。
func TestSigilPrefixesDriveSuggestionMode(t *testing.T) {
	// 2026-10-12（J-1a）：`@` 手动召唤团队已退场，因此它不再是前缀（事实源在 application/assembly/completion.go）。
	// 打 `@` 现在是普通文本，不再进建议面——本用例把它钉成"不再是前缀"。
	for _, sigil := range []string{"/", "#", "$"} {
		model := NewModel(newFakeApp().deps())
		model.textarea.SetValue(sigil)
		model.afterInput()
		if !model.suggMode {
			t.Fatalf("%q 未进入建议模式", sigil)
		}
		updated, _ := model.handleKey(tea.KeyMsg{Type: tea.KeyTab})
		model = updated.(Model)
		got := model.textarea.Value()
		if !strings.HasPrefix(got, sigil) || !strings.HasSuffix(got, " ") || model.suggMode {
			t.Fatalf("%q 接受建议后的输入 = %q（suggMode=%v）", sigil, got, model.suggMode)
		}
	}
	// 进入参数区（含空白）不再弹建议——与后端 Suggestions 的空结果同口径。
	model := NewModel(newFakeApp().deps())
	model.textarea.SetValue("#code prompt")
	model.afterInput()
	if model.suggMode {
		t.Fatal("参数区不该进入建议模式")
	}
}

func TestApplicationEventRefreshesSnapshot(t *testing.T) {
	app := newFakeApp()
	model := NewModel(app.deps())
	app.snapshot.Runtime.Model = "updated"
	updated, command := model.Update(applicationEventMsg{event: protocol.Event{Kind: protocol.EventRuntimeChanged}})
	model = updated.(Model)
	if model.snapshot.Runtime.Model != "updated" || command == nil {
		t.Fatalf("event refresh model=%q command=%v", model.snapshot.Runtime.Model, command)
	}
}

func TestExitEventQuits(t *testing.T) {
	model := NewModel(newFakeApp().deps())
	updated, command := model.Update(applicationEventMsg{event: protocol.Event{Kind: protocol.EventExitRequested}})
	if !updated.(Model).quitting || command == nil {
		t.Fatal("exit event did not request quit")
	}
}

func TestSubmitErrorBecomesUIError(t *testing.T) {
	model := NewModel(newFakeApp().deps())
	updated, _ := model.Update(submitResultMsg{err: errors.New("submit failed")})
	if got := updated.(Model).uiError; got != "submit failed" {
		t.Fatalf("ui error = %q", got)
	}
}

func TestWindowSizeInitializesViewport(t *testing.T) {
	model := NewModel(newFakeApp().deps())
	updated, _ := model.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	model = updated.(Model)
	if !model.ready || model.width != 100 || model.height != 30 || model.textarea.Width() < 1 {
		t.Fatalf("window state = ready:%v width:%d height:%d", model.ready, model.width, model.height)
	}
}

func TestLoadMoreHistoryCommandUsesRequestedLimit(t *testing.T) {
	app := newFakeApp()
	message := loadMoreHistory(app, 42)()
	if result, ok := message.(loadMoreMsg); !ok || result.err != nil || app.loadLimit != 42 {
		t.Fatalf("load result=%#v limit=%d", message, app.loadLimit)
	}
}

func TestTickRefreshesRunningSnapshot(t *testing.T) {
	app := newFakeApp()
	app.snapshot.Chat = protocol.ChatState{Running: true}
	model := NewModel(app.deps())
	updated, command := model.Update(tickMsg(time.Now()))
	if !updated.(Model).snapshot.Chat.Running || command == nil {
		t.Fatal("running tick did not schedule next refresh")
	}
}

// TestEndKeyReturnsToLatestWhileBrowsingEarlierHistory 回看更早历史（窗口未
// 贴尾）时按下 end：既要滚到底，也要把权威窗口拉回最新一页——分页期间新消息
// 不再把窗口拽回尾部，这是 TUI 的显式出口。
func TestEndKeyReturnsToLatestWhileBrowsingEarlierHistory(t *testing.T) {
	app := newFakeApp()
	app.snapshot = protocol.Snapshot{
		Conversation:   []protocol.Message{{Role: "assistant", Content: "old"}},
		TotalMessages:  20,
		HistoryOffset:  5,
		HasMoreHistory: true,
	}
	model := NewModel(app.deps())
	ready, _ := model.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	_, cmd := ready.(Model).Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("end")})
	if cmd == nil {
		t.Fatal("end 在回看历史时必须触发放回最新一页")
	}
	if message, ok := cmd().(loadMoreMsg); !ok || message.err != nil {
		t.Fatalf("end command = %#v", cmd())
	}
	if !app.loadedLatest {
		t.Fatal("LoadLatestHistory was not called")
	}

	// 窗口贴尾时 end 只做 viewport 到底，不再触发窗口重载。
	app.loadedLatest = false
	app.snapshot = protocol.Snapshot{
		Conversation:   []protocol.Message{{Role: "assistant", Content: "new"}},
		TotalMessages:  10,
		HistoryOffset:  0,
		HasMoreHistory: true,
	}
	tailReady, _ := NewModel(app.deps()).Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	tailReady.(Model).Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("end")})
	if app.loadedLatest {
		t.Fatal("贴尾时不应调用 LoadLatestHistory")
	}
}
