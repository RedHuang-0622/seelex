package tui

import (
	"context"
	"fmt"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// history_test.go — 判据 3（TUI 翻页与 GUI 同一口径）的两条纪律：
//
//	1. 自动翻页请求的条数必须**小于一窗**（window/4），否则新旧窗口零重叠；
//	2. 翻页后视口按锚点行守恒（锚点行仍在窗口里 ⇒ 相邻页重叠 ≥1 行）。

func TestHistoryLoadStepIsAQuarterWindow(t *testing.T) {
	cases := []struct{ window, want int }{
		{200, 50},
		{100, 25},
		{4, 1},
		{3, 1},
		{1, 0}, // 未知/退化窗口：交回 owner 用整窗，不猜
		{0, 0},
	}
	for _, testCase := range cases {
		if got := historyLoadStep(testCase.window); got != testCase.want {
			t.Fatalf("historyLoadStep(%d) = %d, want %d", testCase.window, got, testCase.want)
		}
	}
}

// historyPagingApp 是**只做翻页**的假端口：它按真实 owner 的口径模拟一次
// 增量翻页（前插一批更早的行、窗口大小不变），并记录驱动请求的条数。
//
// 这不是端到端读数（真盘上的一页由 wi-p4-store-reads 提供），它只判定驱动侧
// 的两件事：请求步长是否小于一窗、视口守恒公式是否正确。
type historyPagingApp struct {
	*fakeApp
	window   int
	prepend  int
	lastStep int
}

func newHistoryPagingApp(rows, window, prepend int) *historyPagingApp {
	app := &historyPagingApp{fakeApp: newFakeApp(), window: window, prepend: prepend}
	conversation := make([]protocol.Message, 0, rows)
	for index := 0; index < rows; index++ {
		conversation = append(conversation, protocol.Message{
			ID:      fmt.Sprintf("row-%03d", index),
			Role:    "assistant",
			Content: fmt.Sprintf("body-%03d", index),
		})
	}
	app.snapshot = protocol.Snapshot{
		Session:            protocol.SessionState{ID: "sess-history"},
		Conversation:       conversation,
		ConversationWindow: window,
		TotalMessages:      rows * 4,
		HistoryOffset:      rows * 3,
		HasMoreHistory:     true,
	}
	return app
}

func (app *historyPagingApp) LoadMoreHistory(_ context.Context, limit int) error {
	app.lastStep = limit
	if limit <= 0 {
		limit = app.window
	}
	step := limit
	if step > app.prepend {
		step = app.prepend
	}
	earlier := make([]protocol.Message, 0, step)
	for index := 0; index < step; index++ {
		earlier = append(earlier, protocol.Message{
			ID:      fmt.Sprintf("earlier-%03d", index),
			Role:    "assistant",
			Content: fmt.Sprintf("older-%03d", index),
		})
	}
	conversation := append(earlier, app.snapshot.Conversation...)
	// 窗口大小不变：前插多少就从尾部丢多少（与 owner 的 BoundConversationHead 同口径）。
	if len(conversation) > app.window {
		conversation = conversation[:app.window]
	}
	app.snapshot.Conversation = conversation
	app.snapshot.HistoryOffset -= step
	if app.snapshot.HistoryOffset <= 0 {
		app.snapshot.HistoryOffset = 0
		app.snapshot.HasMoreHistory = false
	}
	return nil
}

// LoadLatestHistory 补齐 port.History 的第二个方法（分页用例只关心 LoadMoreHistory）。
func (app *historyPagingApp) LoadLatestHistory(_ context.Context) error { return nil }

func (app *historyPagingApp) deps() Dependencies {
	deps := app.fakeApp.deps()
	deps.History = app
	return deps
}

func TestAutoPagingRequestsIncrementalStepAndKeepsSeamRow(t *testing.T) {
	app := newHistoryPagingApp(40, 200, 200)
	model := NewModel(app.deps())
	ready, _ := model.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	model = ready.(Model)

	seam := app.snapshot.Conversation[0].ID

	// Home = 滚到顶并自动翻页（与 GUI 的 sentinel 同一条路径）。
	afterHome, command := model.Update(tea.KeyMsg{Type: tea.KeyHome})
	model = afterHome.(Model)
	if command == nil {
		t.Fatal("Home 在还有更早历史时必须发出翻页命令")
	}
	// 翻页回执 → 重取快照 → 视口按锚点平移。
	result := command()
	if app.lastStep != historyLoadStep(app.window) {
		t.Fatalf("请求条数 = %d, want %d（必须小于一窗，否则相邻页零重叠）",
			app.lastStep, historyLoadStep(app.window))
	}
	if app.lastStep >= app.window {
		t.Fatalf("请求条数 %d 不小于窗口 %d：新旧窗口会零重叠", app.lastStep, app.window)
	}
	loaded, ok := result.(loadMoreMsg)
	if !ok || loaded.err != nil {
		t.Fatalf("翻页回执 = %#v", result)
	}
	updated, _ := model.Update(loaded)
	model = updated.(Model)

	seamStillThere := false
	for _, message := range model.snapshot.Conversation {
		if message.ID == seam {
			seamStillThere = true
			break
		}
	}
	if !seamStillThere {
		t.Fatalf("接缝行 %s 不在新窗口里：相邻页重叠 = 0（判据 3 不成立）", seam)
	}
	// 每个 assistant 行渲染两行（抬头 + 正文）；前插 50 行 ⇒ 视口应下移 100 行。
	wantOffset := 0 + app.lastStep*2
	if model.viewport.YOffset != wantOffset {
		t.Fatalf("锚点守恒后 YOffset = %d, want %d（= 锚点行前面新增的渲染行数）",
			model.viewport.YOffset, wantOffset)
	}
}

// TestAutoPagingWithoutAnchorStillPages 视口守恒失败不得挡住翻页：窗口里没有
// 可渲染行时，请求照发（能不能看到更早的历史优先于滚动手感）。
func TestAutoPagingWithoutAnchorStillPages(t *testing.T) {
	app := newHistoryPagingApp(4, 200, 4)
	app.snapshot.Conversation = []protocol.Message{{Role: "unknown-role", Content: ""}}
	model := NewModel(app.deps())
	ready, _ := model.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	_, command := ready.(Model).Update(tea.KeyMsg{Type: tea.KeyHome})
	if command == nil {
		t.Fatal("无锚点时翻页被挡住了")
	}
	if result, ok := command().(loadMoreMsg); !ok || result.err != nil || app.lastStep == 0 {
		t.Fatalf("无锚点时翻页未发出：result=%#v step=%d", result, app.lastStep)
	}
}
