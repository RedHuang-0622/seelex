package boardview_test

import (
	"testing"

	"github.com/RedHuang-0622/seelex/driver/boardview"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// 探针：接缝行在 mergeOlder 里必须只留一份（B8）。它不依赖任何前端。
func TestProbeMergePageDedupesSeam(t *testing.T) {
	var c boardview.Cache
	c.ApplySnapshot(port.Snapshot{
		SessionID: "s1",
		Rows: []port.Row{
			{Seq: 3, ID: "m3"},
			{Seq: 4, ID: "m4"},
		},
		Window: port.Window{HasMore: true, WindowSize: 2},
	})
	added := c.MergePage(port.HistoryPage{Rows: []port.Row{
		{Seq: 1, ID: "m1"},
		{Seq: 2, ID: "m2"},
		{Seq: 3, ID: "m3"}, // 接缝行
	}})
	t.Logf("added=%d window=%v older=%v", added, seqs(c.Window()), seqs(c.Older()))
	if got := seqs(c.Window()); len(got) != 4 {
		t.Fatalf("窗口应为 4 行无重复，实得 %v", got)
	}
	if added != 2 {
		t.Fatalf("新增应为 2（接缝行不算），实得 %d", added)
	}
}

func seqs(rows []port.Row) []uint64 {
	out := make([]uint64, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Seq)
	}
	return out
}
