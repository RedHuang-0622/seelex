package gui

import (
	"context"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

type p2HistoryActionsFake struct {
	session string
}

func (f *p2HistoryActionsFake) SearchHistoryFor(
	_ context.Context,
	sessionID, query string,
	limit int,
) (dto.SearchResult, error) {
	f.session = sessionID
	return dto.SearchResult{Query: query}, nil
}

func TestDriverP2HistorySearchUsesCurrentViewSession(t *testing.T) {
	fake := &p2HistoryActionsFake{}
	deps, view := DriverDependencies(DriverPortSet{
		HistorySearchActions: fake,
	}, DriverOptions{InitialSessionID: "s-view"})
	if _, err := deps.HistorySearch.SearchHistory(context.Background(), "goal", 3); err != nil {
		t.Fatalf("SearchHistory: %v", err)
	}
	view.Select("s-next")
	if _, err := deps.HistorySearch.SearchHistory(context.Background(), "goal", 3); err != nil {
		t.Fatalf("SearchHistory after select: %v", err)
	}
	if fake.session != "s-next" {
		t.Fatalf("history.search route = %q, want s-next", fake.session)
	}
}
