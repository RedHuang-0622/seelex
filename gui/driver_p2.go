package gui

import (
	"context"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/driver/port"
)

type driverHistorySearch struct {
	view    *DriverView
	actions port.HistorySearchActions
}

var _ port.HistorySearch = (*driverHistorySearch)(nil)

func (d *driverHistorySearch) SearchHistory(ctx context.Context, query string, limit int) (dto.SearchResult, error) {
	sessionID := strings.TrimSpace(d.view.SessionID())
	if sessionID == "" {
		return dto.SearchResult{}, &UnwiredError{
			Grid:   "历史检索（SearchHistory）｜port.HistorySearch",
			Reason: "当前没有选中会话，history.search 无法确定所属 sessiond",
		}
	}
	return d.actions.SearchHistoryFor(ctx, sessionID, query, limit)
}
