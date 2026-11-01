package tui

import (
	tea "github.com/charmbracelet/bubbletea"
)

// loadOlder 是一次**自动翻页**（滚到顶 / Home）的唯一入口：记锚点 → 按 1/4 窗
// 步长请求上一页。锚点记录失败（窗口里没有任何可渲染行）时不记，翻页照发——
// 守恒不了视口也不该挡住"能不能看到更早的历史"。
func (model Model) loadOlder() (Model, tea.Cmd) {
	if anchor, ok := captureHistoryAnchor(model.snapshot.Conversation, model.width, model.viewport.YOffset); ok {
		model.historyAnchor = &anchor
	}
	return model, loadMoreHistory(model.deps.History, historyLoadStep(model.snapshot.ConversationWindow))
}
