package dot

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// dispatch_kv_test.go —— 任务派发 KV 账本（v30 M3，裁决 8/11/12，D7/S13/S21）：
//   - D7：K→[]Workers 归属派活 Dot 本体——同 Dot 跨窗口共享直读（同一读面、
//     无窗口参数），跨 Dot 物理隔离（他 Dot 账本里根本没有这行）；
//   - S13：完工双路广播的状态机面（none → unread → read）；
//   - S21：T-RESUME——hub 冷启动把"仍标 running 但宿主已死"的 Worker 置
//     interrupted + unread，通知绝不丢；
//   - 账本写序：追加 .jsonl Sync → 原子替换 .json 折叠，崩溃残尾自愈。

func dispatchRecord(id, owner string, workers ...WorkerAssignment) TaskDispatch {
	return TaskDispatch{
		DispatchID: id, OwnerDotID: owner,
		Key:                DispatchKey{SessionID: "cs-group", MessageID: "m-1"},
		InstructionSummary: "把导出链路提速",
		Workers:            workers,
	}
}

func runningWorker(id string) WorkerAssignment {
	return WorkerAssignment{WorkerSessionID: id, RoleID: "backend", TargetWorkspaceID: "proj-a", Status: WorkerRunning, DeliveryReadState: ReadStateNone}
}

// TestTaskDispatchKVSharedAcrossOwnSessionsAndIsolatedAcrossDots 是 D7 的存储层判据：
// 同 Dot 跨窗口共享直读 + 跨 Dot 物理隔离 + 反向索引 + unread→read 状态机。
func TestTaskDispatchKVSharedAcrossOwnSessionsAndIsolatedAcrossDots(t *testing.T) {
	dataRoot := t.TempDir()
	store := New()

	rec := dispatchRecord("dsp-1", "dot-atlas", runningWorker("w-1"), runningWorker("w-2"))
	if err := store.AppendDispatch(dataRoot, rec); err != nil {
		t.Fatalf("AppendDispatch: %v", err)
	}

	// 同 Dot 换窗口：读面没有窗口参数——任何会话窗口直读的都是同一份账本。
	for _, window := range []string{"cs-group", "cs-direct", "cs-a2a-x"} {
		records, err := store.ListDispatches(dataRoot, "dot-atlas")
		if err != nil {
			t.Fatalf("ListDispatches(%s): %v", window, err)
		}
		if len(records) != 1 || len(records[0].Workers) != 2 {
			t.Fatalf("窗口 %s 必须直读完整 K→[]Workers: %+v", window, records)
		}
	}

	// 跨 Dot 物理隔离：vesper 的账本里根本没有 atlas 的派发行。
	if records, err := store.ListDispatches(dataRoot, "dot-vesper"); err != nil || len(records) != 0 {
		t.Fatalf("他 Dot 直读必须是空账本（物理隔离）: %v %+v", err, records)
	}

	// 反向索引：worker_session → (owner, dispatch)。
	found, ok, err := store.FindDispatchByWorker(dataRoot, "w-2")
	if err != nil || !ok || found.Dispatch.OwnerDotID != "dot-atlas" || found.Dispatch.DispatchID != "dsp-1" {
		t.Fatalf("反向索引失灵: ok=%v err=%v %+v", ok, err, found)
	}
	if _, ok, _ := store.FindDispatchByWorker(dataRoot, "w-none"); ok {
		t.Fatal("不存在的 worker 不得命中反向索引")
	}

	// S13 状态机：完工 → unread；消费 → read；再次完工 → 又 unread。
	if err := store.SetWorkerTerminal(dataRoot, "dot-atlas", "dsp-1", "w-1", WorkerDone, "", "output:ref-1"); err != nil {
		t.Fatalf("SetWorkerTerminal: %v", err)
	}
	rec2, ok, _ := store.Dispatch(dataRoot, "dot-atlas", "dsp-1")
	if !ok || rec2.Workers[0].Status != WorkerDone || rec2.Workers[0].DeliveryReadState != ReadStateUnread {
		t.Fatalf("完工必须置 unread: %+v", rec2)
	}
	if rec2.BoardReadState != ReadStateUnread || UnreadCount(rec2) != 1 || DeriveAggregateState(rec2) != AggregateRunning {
		t.Fatalf("看板未读态与聚合态不符: %+v aggregate=%s", rec2, DeriveAggregateState(rec2))
	}
	if err := store.MarkDispatchRead(dataRoot, "dot-atlas", "dsp-1"); err != nil {
		t.Fatalf("MarkDispatchRead: %v", err)
	}
	rec3, _, _ := store.Dispatch(dataRoot, "dot-atlas", "dsp-1")
	if rec3.BoardReadState != ReadStateRead || rec3.Workers[0].DeliveryReadState != ReadStateRead || UnreadCount(rec3) != 0 {
		t.Fatalf("消费后必须原子转 read: %+v", rec3)
	}

	// 全员终态聚合：齐套但未消费 → review；消费后 → settled；有失败 → partial_failed。
	if err := store.SetWorkerTerminal(dataRoot, "dot-atlas", "dsp-1", "w-2", WorkerDone, "", ""); err != nil {
		t.Fatalf("SetWorkerTerminal(w-2): %v", err)
	}
	rec4, _, _ := store.Dispatch(dataRoot, "dot-atlas", "dsp-1")
	if DeriveAggregateState(rec4) != AggregateReview {
		t.Fatalf("齐套未消费应 review: %s", DeriveAggregateState(rec4))
	}
	if err := store.MarkDispatchRead(dataRoot, "dot-atlas", "dsp-1"); err != nil {
		t.Fatalf("MarkDispatchRead(dsp-1): %v", err)
	}
	rec4, _, _ = store.Dispatch(dataRoot, "dot-atlas", "dsp-1")
	if DeriveAggregateState(rec4) != AggregateSettled {
		t.Fatalf("齐套已消费应 settled: %s", DeriveAggregateState(rec4))
	}

	failed := dispatchRecord("dsp-2", "dot-atlas", runningWorker("w-3"), runningWorker("w-4"))
	if err := store.AppendDispatch(dataRoot, failed); err != nil {
		t.Fatalf("AppendDispatch(dsp-2): %v", err)
	}
	_ = store.SetWorkerTerminal(dataRoot, "dot-atlas", "dsp-2", "w-3", WorkerFailed, "build broke", "")
	rec5, _, _ := store.Dispatch(dataRoot, "dot-atlas", "dsp-2")
	if DeriveAggregateState(rec5) != AggregateRunning {
		t.Fatalf("同单还有在途 Worker 应 running: %s", DeriveAggregateState(rec5))
	}
	_ = store.SetWorkerTerminal(dataRoot, "dot-atlas", "dsp-2", "w-4", WorkerDone, "", "")
	rec5, _, _ = store.Dispatch(dataRoot, "dot-atlas", "dsp-2")
	if DeriveAggregateState(rec5) != AggregateReview {
		t.Fatalf("齐套但有未读交付应 review: %s", DeriveAggregateState(rec5))
	}
	_ = store.MarkDispatchRead(dataRoot, "dot-atlas", "dsp-2")
	rec5, _, _ = store.Dispatch(dataRoot, "dot-atlas", "dsp-2")
	if DeriveAggregateState(rec5) != AggregatePartialFailed {
		t.Fatalf("齐套已消费且有失败应 partial_failed: %s", DeriveAggregateState(rec5))
	}

	// 刹停态保护：cancelled 派发不再收完工通知（S22 的防误发面）。
	if _, err := store.MarkDispatchCancelledAndRead(dataRoot, "dot-atlas", "dsp-2"); err != nil {
		t.Fatalf("MarkDispatchCancelledAndRead: %v", err)
	}
	if err := store.SetWorkerTerminal(dataRoot, "dot-atlas", "dsp-2", "w-4", WorkerDone, "", ""); err == nil {
		t.Fatal("cancelled 派发必须拒绝后续完工写（防误发通知）")
	}
}

// TestDispatchLedgerCrashTailSelfHeal —— 追加账本末尾半行（崩溃残尾）跳过，
// 中间坏行显式报错；折叠表完整可重建。
func TestDispatchLedgerCrashTailSelfHeal(t *testing.T) {
	dataRoot := t.TempDir()
	store := New()
	if err := store.AppendDispatch(dataRoot, dispatchRecord("dsp-1", "dot-a", runningWorker("w-1"))); err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := store.AppendDispatch(dataRoot, dispatchRecord("dsp-2", "dot-a", runningWorker("w-2"))); err != nil {
		t.Fatalf("append: %v", err)
	}
	ledger, err := os.OpenFile(DispatchLedgerPath(dataRoot, "dot-a"), os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	if _, err := ledger.WriteString(`{"dispatch_id":"dsp-trunc`); err != nil {
		t.Fatalf("write half line: %v", err)
	}
	_ = ledger.Close()

	records, err := store.ListDispatches(dataRoot, "dot-a")
	if err != nil {
		t.Fatalf("残尾自愈读取失败: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("残尾必须跳过、完整行保留: %d", len(records))
	}

	// 中间坏行：显式报错（不静默吞）。
	full, _ := os.ReadFile(DispatchLedgerPath(dataRoot, "dot-a"))
	poisoned := strings.Replace(string(full), `{"dispatch_id":"dsp-1"`, `NOT_JSON{"dispatch_id":"dsp-1"`, 1)
	if err := os.WriteFile(DispatchLedgerPath(dataRoot, "dot-a"), []byte(poisoned), 0o600); err != nil {
		t.Fatalf("poison: %v", err)
	}
	if _, err := store.ListDispatches(dataRoot, "dot-a"); err == nil {
		t.Fatal("账本中间坏行必须显式报错")
	}
}

// TestDispatchRecoverMarksOrphanedRunningWorkersInterruptedUnread 是 S21（T-RESUME）：
// hub 冷启动扫描账本，宿主已死的 running Worker → interrupted + unread；
// 存活的保持 running；已终态的不动。幂等。
func TestDispatchRecoverMarksOrphanedRunningWorkersInterruptedUnread(t *testing.T) {
	dataRoot := t.TempDir()
	store := New()
	alive := dispatchRecord("dsp-a", "dot-a", runningWorker("w-alive"), runningWorker("w-dead"))
	if err := store.AppendDispatch(dataRoot, alive); err != nil {
		t.Fatalf("append: %v", err)
	}
	blocked := dispatchRecord("dsp-b", "dot-a",
		WorkerAssignment{WorkerSessionID: "w-blocked", Status: WorkerBlockedPermission, DeliveryReadState: ReadStateUnread})
	if err := store.AppendDispatch(dataRoot, blocked); err != nil {
		t.Fatalf("append blocked: %v", err)
	}
	_ = store.SetWorkerTerminal(dataRoot, "dot-a", "dsp-a", "w-x", WorkerDone, "", "") // 无副作用路径外示例

	isAlive := func(workerSessionID string) bool { return workerSessionID == "w-alive" }
	marked, err := store.RecoverInflightDispatches(dataRoot, isAlive)
	if err != nil {
		t.Fatalf("RecoverInflightDispatches: %v", err)
	}
	if len(marked) != 1 || marked[0] != "w-dead" {
		t.Fatalf("只有宿主已死的 running Worker 应被标记: %v", marked)
	}
	rec, _, _ := store.Dispatch(dataRoot, "dot-a", "dsp-a")
	if rec.Workers[0].Status != WorkerRunning {
		t.Fatalf("存活 Worker 必须保持 running: %+v", rec.Workers[0])
	}
	if rec.Workers[1].Status != WorkerInterrupted || rec.Workers[1].DeliveryReadState != ReadStateUnread {
		t.Fatalf("宿主已死的 Worker 必须 interrupted + unread: %+v", rec.Workers[1])
	}
	if rec.BoardReadState != ReadStateUnread {
		t.Fatalf("恢复必须点亮看板未读: %s", rec.BoardReadState)
	}
	// 幂等：第二次恢复零新增。
	again, err := store.RecoverInflightDispatches(dataRoot, isAlive)
	if err != nil || len(again) != 0 {
		t.Fatalf("T-RESUME 必须幂等: %v %v", again, err)
	}
}

// TestDispatchKVConcurrentAppendZeroLoss —— 100 并发派发 + 并发终态写，
// 账本与折叠零丢失（M3 验收：100 并发派发零丢）。
func TestDispatchKVConcurrentAppendZeroLoss(t *testing.T) {
	dataRoot := t.TempDir()
	store := New()
	const total = 100
	var wg sync.WaitGroup
	errCh := make(chan error, total*2)
	for i := 0; i < total; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := "dsp-c-" + strings.Repeat("x", 1) + itoa(i)
			rec := dispatchRecord(id, "dot-hot", runningWorker("w-"+itoa(i)))
			if err := store.AppendDispatch(dataRoot, rec); err != nil {
				errCh <- err
				return
			}
			if err := store.SetWorkerTerminal(dataRoot, "dot-hot", id, "w-"+itoa(i), WorkerDone, "", ""); err != nil {
				errCh <- err
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("并发写丢失: %v", err)
	}
	records, err := store.ListDispatches(dataRoot, "dot-hot")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(records) != total {
		t.Fatalf("100 并发派发必须零丢失: %d", len(records))
	}
	for _, rec := range records {
		if len(rec.Workers) != 1 || rec.Workers[0].Status != WorkerDone {
			t.Fatalf("终态写丢失: %+v", rec)
		}
	}
}

// TestDispatchNormalizeVocabulariesClosed —— 词表封闭与必填校验。
func TestDispatchNormalizeVocabulariesClosed(t *testing.T) {
	store := New()
	dataRoot := t.TempDir()
	bad := []TaskDispatch{
		{DispatchID: "d", OwnerDotID: "", Key: DispatchKey{SessionID: "s", MessageID: "m"}, Workers: []WorkerAssignment{runningWorker("w")}},
		{DispatchID: "d", OwnerDotID: "o", Key: DispatchKey{SessionID: "", MessageID: "m"}, Workers: []WorkerAssignment{runningWorker("w")}},
		{DispatchID: "d", OwnerDotID: "o", Key: DispatchKey{SessionID: "s", MessageID: ""}, Workers: []WorkerAssignment{runningWorker("w")}},
		{DispatchID: "d", OwnerDotID: "o", Key: DispatchKey{SessionID: "s", MessageID: "m"}},
		{DispatchID: "d", OwnerDotID: "o", Key: DispatchKey{SessionID: "s", MessageID: "m"},
			Workers: []WorkerAssignment{{WorkerSessionID: "w", Status: " dancing"}}},
		{DispatchID: "d", OwnerDotID: "o", Key: DispatchKey{SessionID: "s", MessageID: "m"},
			Workers: []WorkerAssignment{{WorkerSessionID: "", Status: WorkerRunning}}},
		{DispatchID: "d", OwnerDotID: "o", Key: DispatchKey{SessionID: "s", MessageID: "m"},
			Workers: []WorkerAssignment{{WorkerSessionID: "w", Status: WorkerRunning, DeliveryReadState: "maybe"}}},
	}
	for i, rec := range bad {
		if err := store.AppendDispatch(dataRoot, rec); err == nil {
			t.Fatalf("case %d 必须拒绝", i)
		}
	}
	// 空 DispatchID 自动生成。
	ok := dispatchRecord("", "dot-a", runningWorker("w-auto"))
	if err := store.AppendDispatch(dataRoot, ok); err != nil {
		t.Fatalf("自动派发号: %v", err)
	}
	records, _ := store.ListDispatches(dataRoot, "dot-a")
	if len(records) != 1 || !strings.HasPrefix(records[0].DispatchID, DispatchIDPrefix) {
		t.Fatalf("派发号前缀判据: %+v", records)
	}
	// 物理布局：账本与折叠表都落在 dots/<id>/ 下。
	if _, err := os.Stat(filepath.Join(dataRoot, "dots", "dot-a", "task_dispatch_kv.jsonl")); err != nil {
		t.Fatalf("账本物理布局: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataRoot, "dots", "dot-a", "task_dispatch_kv.json")); err != nil {
		t.Fatalf("折叠表物理布局: %v", err)
	}
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	digits := ""
	for v > 0 {
		digits = string(rune('0'+v%10)) + digits
		v /= 10
	}
	return digits
}
