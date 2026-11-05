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

func TestEventOfPushIsTheSingleProtocolProjection(t *testing.T) {
	push := port.Push{
		Method:    port.PushEvent,
		SessionID: "sess-1",
		Seq:       9,
		Params:    []byte(`{"payload":{"kind":"turn.started","at":"2026-11-04T10:00:00Z","payload":{"turn_id":"turn-9"}}}`),
	}
	event, ok := boardview.EventOfPush(push)
	if !ok {
		t.Fatal("合法的 event 推送没有被投影")
	}
	if event.Kind != "turn.started" || event.SessionID != "sess-1" || event.Seq != 9 ||
		event.DeliverySeq != 9 || string(event.Payload) != `{"turn_id":"turn-9"}` {
		t.Fatalf("统一事件投影形状错误：%+v payload=%s", event, event.Payload)
	}
	if _, ok := boardview.EventOfPush(port.Push{Method: port.PushSynced}); ok {
		t.Fatal("传输帧 synced 被误投影成业务事件")
	}
	if !boardview.IsGapPush(port.Push{Method: port.PushGap}) ||
		!boardview.IsGapPush(port.Push{Method: port.PushLocalGap}) {
		t.Fatal("线上 gap 与本地 gap 必须走同一条重同步判据")
	}
}

func TestEventOfPushUnwrapsApplicationEvent(t *testing.T) {
	push := port.Push{
		Method: port.PushEvent, SessionID: "sess-1", Seq: 10,
		Params: []byte(`{"payload":{"kind":"application.event","payload":{"kind":"tool.started","revision":4,"request_id":"turn-1","payload":{"id":"tool-1","role":"tool"}}}}`),
	}
	event, ok := boardview.EventOfPush(push)
	if !ok {
		t.Fatal("application.event 没有被投影")
	}
	if event.Kind != "tool.started" || event.Revision != 4 || event.RequestID != "turn-1" ||
		string(event.Payload) != `{"id":"tool-1","role":"tool"}` {
		t.Fatalf("application.event 投影 = %+v payload=%s", event, event.Payload)
	}
}

func seqs(rows []port.Row) []uint64 {
	out := make([]uint64, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Seq)
	}
	return out
}
