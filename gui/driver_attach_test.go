package gui

import (
	"context"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/driver/port"
)

// attachReads 是同时实现 Reads+Attacher 的测试替身：记录每次 Attach 的书签，
// 回放预置的 Attachment。
type attachReads struct {
	snapshotCalls int
	attaches      []attachCall
	result        port.Attachment
	err           error
}

type attachCall struct {
	sessionID string
	afterSeq  uint64
	epoch     uint64
	noWake    bool
}

func (r *attachReads) Snapshot(context.Context, string, int) (port.Snapshot, error) {
	r.snapshotCalls++
	return port.Snapshot{}, nil
}

func (r *attachReads) History(_ context.Context, _ string, beforeSeq uint64, _ int) (port.HistoryPage, error) {
	return port.HistoryPage{Window: port.Window{NextBeforeSeq: beforeSeq}}, nil
}

func (r *attachReads) Attach(_ context.Context, sessionID string, afterSourceSeq, knownHostEpoch uint64, _ int, noWake bool) (port.Attachment, error) {
	if r.err != nil {
		return port.Attachment{}, r.err
	}
	r.attaches = append(r.attaches, attachCall{sessionID: sessionID, afterSeq: afterSourceSeq, epoch: knownHostEpoch, noWake: noWake})
	return r.result, nil
}

func attachTestSnapshot() port.Attachment {
	return port.Attachment{
		Snapshot: port.Snapshot{
			SessionID: "s-attach",
			Rows: []port.Row{
				{Seq: 117, ID: "m-117", Role: "user", Content: "第 117 行"},
			},
			Window: port.Window{Limit: 50, WindowSize: 50},
		},
		HostEpoch: 7,
		Watermark: 118,
		Catchup: &port.EventPage{
			SessionID:    "s-attach",
			NextAfterSeq: 119,
		},
		CatchupRows: []port.Row{
			{Seq: 118, ID: "m-118", Role: "assistant", Content: "第 118 行"},
			{Seq: 119, ID: "m-119", Role: "assistant", Content: "第 119 行"},
		},
	}
}

// 判据（B3c-4）：视图快照读改走 `session.attach`——第一次带空书签，之后每次带
// 记忆的 (watermark, hostEpoch)；补读行接进窗口尾部；整份安装（resync=full）时
// 丢掉已翻的旧页。
func TestDriverViewSnapshotUsesAttachBookmark(t *testing.T) {
	reads := &attachReads{result: attachTestSnapshot()}
	view := &DriverView{reads: reads}
	view.Select("s-attach")
	ctx := context.Background()

	if _, err := view.snapshot(ctx); err != nil {
		t.Fatalf("首次快照失败：%v", err)
	}
	if len(reads.attaches) != 1 {
		t.Fatalf("读面没有走 Attach（snapshot 调用 %d 次）", reads.snapshotCalls)
	}
	if calls := reads.attaches[0]; calls.afterSeq != 0 || calls.epoch != 0 {
		t.Fatalf("首次挂接书签 = (%d,%d)，期望 (0,0)", calls.afterSeq, calls.epoch)
	}

	if _, err := view.snapshot(ctx); err != nil {
		t.Fatalf("第二次快照失败：%v", err)
	}
	if calls := reads.attaches[1]; calls.afterSeq != 119 || calls.epoch != 7 {
		t.Fatalf("第二次挂接书签 = (%d,%d)，期望 (119,7)——watermark 与补读推进值取大",
			calls.afterSeq, calls.epoch)
	}

	// 补读行接进窗口尾部（118、119），且书签记忆按会话分开。
	view.Select("s-other")
	if _, err := view.snapshot(ctx); err != nil {
		t.Fatalf("切换会话快照失败：%v", err)
	}
	if calls := reads.attaches[2]; calls.sessionID != "s-other" || calls.afterSeq != 0 {
		t.Fatalf("新会话挂接 = (%s,%d)，期望从空书签开始", calls.sessionID, calls.afterSeq)
	}
}

// resync=full = 旧缓存不可核验：整份重装，已翻的旧页一并丢掉。
func TestDriverViewSnapshotResyncFullDropsOlderPages(t *testing.T) {
	reads := &attachReads{result: attachTestSnapshot()}
	reads.result.Resync = "full"
	view := &DriverView{reads: reads}
	view.Select("s-attach")
	view.view.MergePage(port.HistoryPage{
		SessionID: "s-attach",
		Rows:      []port.Row{{Seq: 100, ID: "m-100", Role: "user", Content: "旧行"}},
		Window:    port.Window{HasMore: true},
	})
	if len(view.view.Older()) != 1 {
		t.Fatalf("前置条件不成立：旧页没进缓存")
	}

	if _, err := view.snapshot(context.Background()); err != nil {
		t.Fatalf("快照失败：%v", err)
	}
	if len(view.view.Older()) != 0 {
		t.Fatalf("resync=full 后旧页仍在：%v", view.view.Older())
	}
}

// 判据（B4）：后台同步按记忆书签 Attach 非当前会话，推进书签；失败进入退避。
// 内存上界 ≤8 会话，超限按 lastAttempt 最旧先走。
func TestDriverViewBackgroundSyncAdvancesBookmarks(t *testing.T) {
	reads := &attachReads{result: attachTestSnapshot()}
	view := &DriverView{reads: reads}
	view.view.Select("s-current")
	view.bookmarks = map[string]*sessionBookmark{}
	seed := func(id string, watermark uint64) {
		view.bookmarks[id] = &sessionBookmark{hostEpoch: 7, watermark: watermark}
	}
	seed("s-a", 100)
	seed("s-b", 200)
	seed("s-c", 300)

	view.syncBackgroundOnce(context.Background())

	if len(reads.attaches) != 3 {
		t.Fatalf("后台挂接 %d 次，期望 3（当前会话除外）", len(reads.attaches))
	}
	for _, call := range reads.attaches {
		if call.sessionID == "s-current" {
			t.Fatal("当前会话不该进后台同步")
		}
		switch call.sessionID {
		case "s-a":
			if call.afterSeq != 100 || call.epoch != 7 {
				t.Fatalf("s-a 书签 = (%d,%d)，期望 (100,7)", call.afterSeq, call.epoch)
			}
		case "s-b":
			if call.afterSeq != 200 {
				t.Fatalf("s-b 书签 = %d，期望 200", call.afterSeq)
			}
		case "s-c":
			if call.afterSeq != 300 {
				t.Fatalf("s-c 书签 = %d，期望 300", call.afterSeq)
			}
		default:
			t.Fatalf("意外的目标会话 %q", call.sessionID)
		}
	}
	if got := view.bookmarks["s-a"].watermark; got != 119 {
		t.Fatalf("s-a 书签推进 = %d，期望 119（回执 watermark=118 与补读 NextAfterSeq=119 取大）", got)
	}

	// 失败进入退避：下一轮不重试仍在退避期的会话。
	reads.attaches = nil
	reads.err = context.DeadlineExceeded
	view.syncBackgroundOnce(context.Background())
	reads.err = nil
	reads.attaches = nil
	view.syncBackgroundOnce(context.Background())
	if len(reads.attaches) != 0 {
		t.Fatalf("退避期内的会话被重试了：%d 次", len(reads.attaches))
	}
}

// 目标数上界：书签多于 8 个时只取 lastAttempt 最旧的 8 个（内存上界纪律）。
func TestDriverViewBackgroundSyncCapsTargets(t *testing.T) {
	reads := &attachReads{result: attachTestSnapshot()}
	view := &DriverView{reads: reads}
	view.view.Select("s-current")
	view.bookmarks = map[string]*sessionBookmark{}
	for i := 0; i < 12; i++ {
		id := "s-" + string(rune('a'+i))
		view.bookmarks[id] = &sessionBookmark{watermark: uint64(i + 1)}
	}
	view.syncBackgroundOnce(context.Background())
	if len(reads.attaches) != 8 {
		t.Fatalf("后台挂接 %d 次，期望 ≤8", len(reads.attaches))
	}
}

// 判据（RC-1）：后台书签轮询的 Attach 必须带 noWake=true——被 LRU 淘汰的会话
// 若被轮询唤醒复活，hub 会出现"唤醒↔淘汰"死循环（epoch 攀升、进程堆积）。
func TestDriverViewBackgroundSyncAttachesWithNoWake(t *testing.T) {
	reads := &attachReads{result: attachTestSnapshot()}
	view := &DriverView{reads: reads}
	view.view.Select("s-current")
	view.bookmarks = map[string]*sessionBookmark{}
	view.bookmarks["s-a"] = &sessionBookmark{hostEpoch: 7, watermark: 100}

	view.syncBackgroundOnce(context.Background())

	if len(reads.attaches) != 1 {
		t.Fatalf("后台挂接 %d 次，期望 1", len(reads.attaches))
	}
	if !reads.attaches[0].noWake {
		t.Fatal("后台同步的 Attach 没带 noWake=true（会把被淘汰的会话唤醒复活）")
	}
}

// 判据（RC-1 的另一半）：前台挂接（用户回到会话的 snapshot 路径）保持 noWake=false
// ——宿主不在时照常唤醒，用户面前必须能拉起会话。
func TestDriverViewForegroundAttachDoesNotSetNoWake(t *testing.T) {
	reads := &attachReads{result: attachTestSnapshot()}
	view := &DriverView{reads: reads}
	view.Select("s-attach")

	if _, err := view.snapshot(context.Background()); err != nil {
		t.Fatalf("前台快照失败：%v", err)
	}
	if len(reads.attaches) != 1 {
		t.Fatalf("前台挂接 %d 次，期望 1", len(reads.attaches))
	}
	if reads.attaches[0].noWake {
		t.Fatal("前台挂接不许带 noWake=true（用户回到会话必须照常唤醒）")
	}
}

// 判据（C）：补读页没补完（HasMore=true）时，书签只能停在已交付的最后一行，
// 不能直接跳到 watermark——水位是"基线已覆盖到"的点，补读页与基线之间的行
// 还没进窗口，书签越过它们 = 下一轮 attach 不再请求这些持久行。
func TestDriverViewBookmarkStopsAtUndrainedCatchup(t *testing.T) {
	reads := &attachReads{result: undrainedCatchupAttachment()}
	view := &DriverView{reads: reads}
	view.Select("s-attach")
	view.bookmarks = map[string]*sessionBookmark{"s-attach": {hostEpoch: 7, watermark: 1}}
	ctx := context.Background()

	if _, err := view.snapshot(ctx); err != nil {
		t.Fatalf("挂接失败：%v", err)
	}
	if got := view.bookmarks["s-attach"].watermark; got != 3 {
		t.Fatalf("补读页 has_more=true 时书签推进到 %d，期望 3（已交付的最后一行）；"+
			"越过它会让 4,5 这两条持久行再也不会被补读", got)
	}
	if rows := seqsOf(view.view.Window()); !containsAll(rows, 2, 3, 6, 7) {
		t.Fatalf("补读行没有进窗口：窗口=%v，期望含 2,3（更早段）与 6,7（基线）", rows)
	}

	// 下一轮从 3 继续补：4,5 进窗口，补读完（has_more=false）后书签才到水位 7。
	reads.result = port.Attachment{
		Snapshot:  undrainedCatchupAttachment().Snapshot,
		HostEpoch: 7,
		Watermark: 7,
		Catchup:   &port.EventPage{SessionID: "s-attach", NextAfterSeq: 5, HasMore: false},
		CatchupRows: []port.Row{
			{Seq: 4, ID: "m-4", Role: "user", Content: "第 4 行"},
			{Seq: 5, ID: "m-5", Role: "assistant", Content: "第 5 行"},
		},
	}
	if _, err := view.snapshot(ctx); err != nil {
		t.Fatalf("第二轮挂接失败：%v", err)
	}
	if len(reads.attaches) != 2 || reads.attaches[1].afterSeq != 3 {
		t.Fatalf("第二轮 attach 的书签 = %+v，期望从 3 继续补（不能跳过未补完的持久行）", reads.attaches)
	}
	if got := view.bookmarks["s-attach"].watermark; got != 7 {
		t.Fatalf("补读补完后书签 = %d，期望 7（watermark）", got)
	}
	if rows := seqsOf(view.view.Window()); !isContiguous(rows) || rows[0] != 2 || rows[len(rows)-1] != 7 {
		t.Fatalf("两轮补读后窗口应连续为 2..7，实得 %v", rows)
	}
}

// undrainedCatchupAttachment：基线只有最新两行 6,7，补读页 2,3 还有后续（4,5），
// 水位 7。书签 1 → 书签最多推进到 3。
func undrainedCatchupAttachment() port.Attachment {
	return port.Attachment{
		Snapshot: port.Snapshot{
			SessionID: "s-attach",
			Rows: []port.Row{
				{Seq: 6, ID: "m-6", Role: "user", Content: "第 6 行"},
				{Seq: 7, ID: "m-7", Role: "assistant", Content: "第 7 行"},
			},
			Window: port.Window{Limit: 2, WindowSize: 2, HasMore: true},
		},
		HostEpoch: 7,
		Watermark: 7,
		Catchup:   &port.EventPage{SessionID: "s-attach", NextAfterSeq: 3, HasMore: true},
		CatchupRows: []port.Row{
			{Seq: 2, ID: "m-2", Role: "user", Content: "第 2 行"},
			{Seq: 3, ID: "m-3", Role: "assistant", Content: "第 3 行"},
		},
	}
}

func seqsOf(rows []port.Row) []uint64 {
	out := make([]uint64, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.Seq)
	}
	return out
}

func containsAll(rows []uint64, want ...uint64) bool {
	seen := make(map[uint64]bool, len(rows))
	for _, seq := range rows {
		seen[seq] = true
	}
	for _, seq := range want {
		if !seen[seq] {
			return false
		}
	}
	return true
}

func isContiguous(rows []uint64) bool {
	for i := 1; i < len(rows); i++ {
		if rows[i] != rows[i-1]+1 {
			return false
		}
	}
	return true
}

// 判据（反孤立门禁）：boardview 的 WindowContiguous / MergeRebuilt 必须有**生产
// 消费者**。窗口出洞（压缩/截短/补读缺页）或接缝失效重建时经既有 report 通道
// 记一次（带 sessionID、首末 seq、行数）；同一异常不随每次快照刷屏。
func TestDriverViewSnapshotReportsWindowAnomalyOnce(t *testing.T) {
	reports := &reportRecorder{}
	reads := &attachReads{result: port.Attachment{
		Snapshot: port.Snapshot{
			SessionID: "s-gap",
			Rows: []port.Row{
				{Seq: 1, ID: "m-1", Role: "user", Content: "第 1 行"},
				{Seq: 2, ID: "m-2", Role: "assistant", Content: "第 2 行"},
				// 缺 3：会话被截短/压缩后的窗口内部空洞。
				{Seq: 4, ID: "m-4", Role: "user", Content: "第 4 行"},
			},
			Window: port.Window{Limit: 3, WindowSize: 3},
		},
		HostEpoch: 7,
		Watermark: 4,
	}}
	view := &DriverView{reads: reads, report: reports.record}
	view.Select("s-gap")
	ctx := context.Background()

	if _, err := view.snapshot(ctx); err != nil {
		t.Fatalf("挂接失败：%v", err)
	}
	if len(reports.messages) != 1 {
		t.Fatalf("窗口空洞没有经 report 发声：reports=%v", reports.messages)
	}
	message := reports.messages[0]
	for _, want := range []string{"s-gap", "窗口内部有空洞", "首行 seq=1", "末行 seq=4", "3 行"} {
		if !strings.Contains(message, want) {
			t.Fatalf("异常报告缺少 %q：%s", want, message)
		}
	}

	// 同一异常不随每次快照刷屏。
	if _, err := view.snapshot(ctx); err != nil {
		t.Fatalf("第二次挂接失败：%v", err)
	}
	if len(reports.messages) != 1 {
		t.Fatalf("同一窗口异常重复上报：%v", reports.messages)
	}

	// MergeRebuilt 是另一个消费者：接缝失效重建锚点后必须发声。
	view.view.MergePage(port.HistoryPage{
		Rows:   []port.Row{{Seq: 10}, {Seq: 11}, {Seq: 12}},
		Window: port.Window{HasMore: true, SeamFound: false},
	})
	if !view.view.MergeRebuilt() {
		t.Fatal("前置条件：接缝失效没有重建锚点")
	}
	if _, err := view.snapshot(ctx); err != nil {
		t.Fatalf("重建后挂接失败：%v", err)
	}
	if len(reports.messages) != 2 {
		t.Fatalf("接缝失效重建没有经 report 发声：%v", reports.messages)
	}
	if last := reports.messages[len(reports.messages)-1]; !strings.Contains(last, "重建锚点") {
		t.Fatalf("重建报告缺少原因：%s", last)
	}
}
