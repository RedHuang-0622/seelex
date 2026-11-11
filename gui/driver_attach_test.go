package gui

import (
	"context"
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
