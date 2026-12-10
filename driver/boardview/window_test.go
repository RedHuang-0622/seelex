package boardview_test

// 窗口连续性（B）与接缝失效（D）的探针。
//
// 三条空洞来源各一条用例：
//  1. 基线前移：新 tail 的首行晚于旧 tail 的首行，旧 tail 被整体替换后，夹在
//     更早段与新 tail 之间的行两边都不在（539/540 永久丢失）；
//  2. 陈旧基线：ExtendTail 已经接进窗口的新行，被一份更旧的 tail 整体替换抹掉；
//  3. 翻到首行后新行：更早段一直顶到 seq 1 之后，基线前移仍不能在窗口中间留洞。

import (
	"testing"

	"github.com/RedHuang-0622/seelex/driver/boardview"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// rows 造一段连续行（含首尾）。
func rows(from, to uint64) []port.Row {
	out := make([]port.Row, 0, to-from+1)
	for seq := from; seq <= to; seq++ {
		out = append(out, port.Row{Seq: seq, ID: "m-" + itoa(seq), Role: "user", Content: "第 " + itoa(seq) + " 行"})
	}
	return out
}

func itoa(seq uint64) string {
	if seq == 0 {
		return "0"
	}
	var digits [20]byte
	pos := len(digits)
	for seq > 0 {
		pos--
		digits[pos] = byte('0' + seq%10)
		seq /= 10
	}
	return string(digits[pos:])
}

func snapshot(rows []port.Row, hasMore bool) port.Snapshot {
	return port.Snapshot{
		SessionID: "sess-window",
		Rows:      rows,
		Window:    port.Window{HasMore: hasMore, WindowSize: len(rows)},
	}
}

// assertContiguous 断言窗口内部按 Seq 严格升序、无重复、无空洞。
func assertContiguous(t *testing.T, got []port.Row) {
	t.Helper()
	if len(got) < 2 {
		return
	}
	for i := 1; i < len(got); i++ {
		if got[i].Seq != got[i-1].Seq+1 {
			t.Fatalf("窗口在 %d→%d 处不连续（应为 +1）：%v", got[i-1].Seq, got[i].Seq, seqs(got))
		}
	}
}

func containsSeq(rows []port.Row, seq uint64) bool {
	for _, row := range rows {
		if row.Seq == seq {
			return true
		}
	}
	return false
}

// 缺陷 1：基线前移不得把夹在中间的旧 tail 行变成永久空洞。
func TestWindowKeepsRowsDisplacedByNewerBaseline(t *testing.T) {
	var c boardview.Cache
	c.ApplySnapshot(snapshot(rows(539, 738), true))
	if added := c.MergePage(port.HistoryPage{
		Rows:   rows(339, 539), // 含接缝行 539
		Window: port.Window{HasMore: true, WindowSize: 200, SeamFound: true},
	}); added != 200 {
		t.Fatalf("前置条件：翻页新增 %d 行，期望 200", added)
	}
	c.ApplySnapshot(snapshot(rows(541, 740), true)) // 新基线前移两行

	assertContiguous(t, c.Window())
	if !c.WindowContiguous() {
		t.Fatalf("WindowContiguous()=false：窗口在基线前移后出现空洞 %v", seqs(c.Window()))
	}
	for _, seq := range []uint64{539, 540} {
		if !containsSeq(c.Window(), seq) {
			t.Fatalf("seq %d 不在窗口里：被旧 tail 与新 tail 双向丢弃（永久空洞），窗口=%v", seq, seqs(c.Window()))
		}
	}
}

// 缺陷 1（ExtendTail 一侧）：补读行已进窗口后，一份更旧的基线不得把它们抹掉。
func TestExtendTailRowsSurviveStaleSnapshot(t *testing.T) {
	var c boardview.Cache
	c.ApplySnapshot(snapshot(rows(539, 738), true))
	if added := c.ExtendTail(rows(739, 740)); added != 2 {
		t.Fatalf("ExtendTail 新增 %d 行，期望 2", added)
	}
	c.ApplySnapshot(snapshot(rows(539, 738), true)) // 陈旧基线：不含 739/740

	for _, seq := range []uint64{739, 740} {
		if !containsSeq(c.Window(), seq) {
			t.Fatalf("补读行 seq %d 被陈旧基线抹掉：窗口=%v", seq, seqs(c.Window()))
		}
	}
	assertContiguous(t, c.Window())
}

// 缺陷 1（翻到首行后新行）：更早段顶到 seq 1 之后，基线前移仍不得留洞。
func TestWindowStaysContiguousAfterPagingToFirstRowThenNewRows(t *testing.T) {
	var c boardview.Cache
	c.ApplySnapshot(snapshot(rows(539, 738), true))
	if added := c.MergePage(port.HistoryPage{
		Rows:   rows(1, 539),
		Window: port.Window{HasMore: false, WindowSize: 200, SeamFound: true},
	}); added != 538 {
		t.Fatalf("前置条件：翻到首行新增 %d 行，期望 538", added)
	}
	c.ExtendTail(rows(739, 740))
	c.ApplySnapshot(snapshot(rows(541, 740), true))

	assertContiguous(t, c.Window())
	if got := c.Window(); len(got) != 740 || got[0].Seq != 1 || got[len(got)-1].Seq != 740 {
		t.Fatalf("窗口应为 1..740 连续，实得 %d 行 [%v]", len(got), seqs(got))
	}
}

// 缺陷 4（D）：SeamFound=false 且回执没有带来任何更早的行 = 接缝已不存在
// （压缩/截短/越界）。驱动必须按回执重建锚点，不能静默 added=0。
func TestMergePageRebuildsAnchorWhenSeamIsMissing(t *testing.T) {
	var c boardview.Cache
	c.ApplySnapshot(snapshot(rows(539, 738), true))
	c.MergePage(port.HistoryPage{
		Rows:   rows(339, 539),
		Window: port.Window{HasMore: true, WindowSize: 200, SeamFound: true},
	})
	if len(c.Older()) == 0 {
		t.Fatal("前置条件：更早段没进去")
	}

	// 会话被压缩/截短：请求的接缝（339）已不存在，回执给的是最新页 541..740。
	added := c.MergePage(port.HistoryPage{
		Rows:   rows(541, 740),
		Window: port.Window{HasMore: true, WindowSize: 200, SeamFound: false},
	})
	if !c.MergeRebuilt() {
		t.Fatal("SeamFound=false 且页内行全部落在窗口已有区间：没有重建锚点")
	}
	if added == 0 {
		t.Fatal("接缝失效被静默折叠成 added=0（用户会以为加载更早没反应）")
	}
	if len(c.Older()) != 0 {
		t.Fatalf("重建锚点后更早段必须清空，实得 %v", c.Older())
	}
	if len(c.Window()) != 200 || c.Window()[0].Seq != 541 {
		t.Fatalf("重建后窗口应只有回执页 541..740，实得 %v", seqs(c.Window()))
	}
}

// 反向判据：SeamFound=false 但回执确实带来了更早的行时照常合并，不误触发重建。
func TestMergePageKeepsMergingWhenMissingSeamStillTravelsEarlier(t *testing.T) {
	var c boardview.Cache
	c.ApplySnapshot(snapshot(rows(539, 738), true))
	added := c.MergePage(port.HistoryPage{
		Rows:   rows(339, 539),
		Window: port.Window{HasMore: true, WindowSize: 200, SeamFound: false},
	})
	if c.MergeRebuilt() {
		t.Fatal("回执带来了更早的行（339..538），不该按接缝失效重建锚点")
	}
	if added != 200 {
		t.Fatalf("正常合并新增 %d 行，期望 200", added)
	}
	assertContiguous(t, c.Window())
}

// 窗口连续性判据必须自己报出空洞（压缩断层是唯一合法例外，由 SeamFound 重建标记）。
func TestWindowContiguousReportsHole(t *testing.T) {
	var c boardview.Cache
	c.ApplySnapshot(port.Snapshot{
		SessionID: "sess-window",
		Rows:      append(rows(1, 10), rows(12, 20)...),
		Window:    port.Window{WindowSize: 20},
	})
	if c.WindowContiguous() {
		t.Fatalf("窗口 1..10,12..20 内部有洞（缺 11），WindowContiguous 却是 true")
	}
}

// 有界性：没有翻过页时，窗口就是最新一页——基线前移（流式新行）后旧 tail 被顶掉
// 的行必须丢弃，不能被"补缝"逻辑无限堆进窗口。
func TestApplySnapshotDropsRowsShiftedOutOfTailWhenNotPaging(t *testing.T) {
	var c boardview.Cache
	c.ApplySnapshot(snapshot(rows(1, 100), true))
	c.ApplySnapshot(snapshot(rows(11, 110), true)) // 新行 101..110 发布，基线前移 10 行

	got := c.Window()
	if len(got) != 100 || got[0].Seq != 11 || got[len(got)-1].Seq != 110 {
		t.Fatalf("没翻页时窗口必须跟随最新一页（有界 100 行），实得 %d 行 [%v]", len(got), seqs(got))
	}
}
