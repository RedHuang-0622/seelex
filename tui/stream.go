package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/RedHuang-0622/seelex/kernel/event"
)

type applicationEventMsg struct{ event event.Event }
type submitResultMsg struct{ err error }
type loadMoreMsg struct{ err error }
type tickMsg time.Time

func waitApplicationEvent(subscription event.Subscription) tea.Cmd {
	return func() tea.Msg {
		event, ok := <-subscription.Events
		if !ok {
			return applicationEventMsg{}
		}
		return applicationEventMsg{event: event}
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
