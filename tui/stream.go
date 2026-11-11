package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

type applicationEventMsg struct{ event protocol.Event }
type submitResultMsg struct{ err error }
type loadMoreMsg struct{ err error }
type tickMsg time.Time

// waitApplicationEvent 挂起等待下一条事件（events 由 Dependencies.Events 交回，
// 生产者不关通道，见 dependencies.go 的 EventReader 注释）。
func waitApplicationEvent(events <-chan protocol.Event) tea.Cmd {
	return func() tea.Msg {
		envelope, ok := <-events
		if !ok {
			return applicationEventMsg{}
		}
		return applicationEventMsg{event: envelope}
	}
}

func submitInput(submission Submitter, input string) tea.Cmd {
	return func() tea.Msg { return submitResultMsg{err: submission.Submit(context.Background(), input)} }
}

func loadMoreHistory(history HistoryPager, limit int) tea.Cmd {
	return func() tea.Msg { return loadMoreMsg{err: history.LoadMoreHistory(context.Background(), limit)} }
}

func loadLatestHistory(history HistoryPager) tea.Cmd {
	return func() tea.Msg { return loadMoreMsg{err: history.LoadLatestHistory(context.Background())} }
}

// tickEvery 每 d 间隔发送一次 tickMsg，用于刷新界面中的时间显示等。
func tickEvery(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(t time.Time) tea.Msg { return tickMsg(t) })
}
