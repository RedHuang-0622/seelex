package sessionstatus

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// 未读只在**真终态转换**（running → idle）上打标：后台会话跑完 → 未读；
// 视图会话跑完 → 不标。
func TestNoteChatMarksUnreadOnlyOnTerminalTransition(t *testing.T) {
	table := NewTable("")
	// 首次观察到空闲（冷启动）：不标未读。
	if table.NoteChat("s-1", false, false, "") {
		t.Fatal("首次空闲观察不应改账本")
	}
	if _, ok := table.Get("s-1"); ok {
		t.Fatal("没有事实变化时不该产生账本行")
	}
	// 后台会话开跑 → 结束：标未读。
	table.NoteChat("s-1", true, false, "")
	if !table.NoteChat("s-1", false, false, "") {
		t.Fatal("running → idle 应当改账本")
	}
	record, ok := table.Get("s-1")
	if !ok || !record.Unread {
		t.Fatalf("后台会话跑完应为未读，得到 %+v", record)
	}
	// 视图会话跑完：不标未读。
	table.NoteChat("s-2", true, true, "")
	table.NoteChat("s-2", false, true, "")
	if record, ok := table.Get("s-2"); ok && record.Unread {
		t.Fatalf("视图会话跑完不该标未读：%+v", record)
	}
}

// 打开会话清未读，但**不动**失败分类（红点只按重试/删除消失）。
func TestMarkViewedClearsUnreadKeepsFailure(t *testing.T) {
	table := NewTable("")
	table.NoteChat("s-1", true, false, "")
	table.NoteChat("s-1", false, false, "server_unavailable")
	record, _ := table.Get("s-1")
	if !record.Unread || record.FailureKind != "server_unavailable" {
		t.Fatalf("前置失败：%+v", record)
	}
	if !table.MarkViewed("s-1") {
		t.Fatal("MarkViewed 应改账本")
	}
	record, _ = table.Get("s-1")
	if record.Unread {
		t.Fatal("打开会话后未读应清掉")
	}
	if record.FailureKind != "server_unavailable" {
		t.Fatalf("打开会话不该清失败分类：%+v", record)
	}
	// 已读再读：无变化。
	if table.MarkViewed("s-1") {
		t.Fatal("重复 MarkViewed 不该改账本")
	}
}

// 重试（新回合开始）立刻清掉失败分类，不等这一轮跑完。
func TestRetryClearsFailureImmediately(t *testing.T) {
	table := NewTable("")
	table.NoteChat("s-1", true, false, "")
	table.NoteChat("s-1", false, false, "quota_exhausted")
	if record, _ := table.Get("s-1"); record.FailureKind != "quota_exhausted" {
		t.Fatalf("前置失败：%+v", record)
	}
	if !table.NoteChat("s-1", true, false, "") {
		t.Fatal("重试开始应改账本")
	}
	if record, _ := table.Get("s-1"); record.FailureKind != "" {
		t.Fatalf("重试开始后红点应立刻消失：%+v", record)
	}
}

// 删除会话 → 墓碑行落盘 → 重新 Load 后该 id 消失。
func TestForgetWritesTombstone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session-status.jsonl")
	table := NewTable(path)
	table.NoteChat("s-1", true, false, "")
	table.NoteChat("s-1", false, false, "")
	if err := table.Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	if !table.Forget("s-1") {
		t.Fatal("Forget 应改账本")
	}
	if _, ok := table.Get("s-1"); ok {
		t.Fatal("删除后 L1 不该还有该行")
	}
	if err := table.Flush(); err != nil {
		t.Fatalf("flush tombstone: %v", err)
	}
	reopened := NewTable(path)
	if err := reopened.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}
	if _, ok := reopened.Get("s-1"); ok {
		t.Fatal("墓碑行应让该 id 在重载后消失")
	}
}

// 持久化往返：未读 + 失败分类跨重启存活（用户要求"未读持久化"）。
func TestUnreadAndFailureSurviveReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session-status.jsonl")
	table := NewTable(path)
	table.NoteChat("s-1", true, false, "")
	table.NoteChat("s-1", false, false, "context_exhausted")
	if err := table.Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	reopened := NewTable(path)
	if err := reopened.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}
	record, ok := reopened.Get("s-1")
	if !ok || !record.Unread || record.FailureKind != "context_exhausted" {
		t.Fatalf("重载后事实丢失：%+v ok=%v", record, ok)
	}
}

// 串行落表：多次写同一会话只落一行（L1 合并 + 队列去重），且顺序按首次登记。
func TestFlushCoalescesAndKeepsOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session-status.jsonl")
	table := NewTable(path)
	table.NoteChat("s-b", true, false, "")
	table.NoteChat("s-a", true, false, "")
	table.NoteChat("s-a", false, false, "")
	table.NoteChat("s-b", false, false, "") // s-b 再变一次（合并后才落表）
	if err := table.Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	// s-b 只有一行（终态值），s-a 一行；顺序 = 首次登记顺序。
	lines := 0
	for _, b := range data {
		if b == '\n' {
			lines++
		}
	}
	if lines != 2 {
		t.Fatalf("同一会话应合并成一行，得到 %d 行：%s", lines, data)
	}
	reopened := NewTable(path)
	if err := reopened.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}
	record, ok := reopened.Get("s-b")
	if !ok || !record.Unread {
		t.Fatalf("s-b 终态应落成未读：%+v", record)
	}
	// 落表后队列清空：再 flush 无副作用。
	if err := table.Flush(); err != nil {
		t.Fatalf("second flush: %v", err)
	}
}

// 并发写：单写者串行落表，不丢行、不 panic（-race 下也成立）。
func TestConcurrentNoteChatAndFlush(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session-status.jsonl")
	table := NewTable(path)
	var wait sync.WaitGroup
	for index := 0; index < 32; index++ {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			id := "s-" + string(rune('a'+index%8))
			table.NoteChat(id, true, false, "")
			table.NoteChat(id, false, false, "")
			if err := table.Flush(); err != nil {
				t.Errorf("flush: %v", err)
			}
		}(index)
	}
	wait.Wait()
	if err := table.Flush(); err != nil {
		t.Fatalf("final flush: %v", err)
	}
	reopened := NewTable(path)
	if err := reopened.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(reopened.Snapshot()) == 0 {
		t.Fatal("并发写之后账本不该是空的")
	}
}

// 未绑定文件 = 纯内存模式：Flush 清队列不报错，事实仍可读。
func TestUnboundTableIsMemoryOnly(t *testing.T) {
	table := NewTable("")
	table.NoteChat("s-1", true, false, "")
	table.NoteChat("s-1", false, false, "")
	if err := table.Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	if record, ok := table.Get("s-1"); !ok || !record.Unread {
		t.Fatalf("内存模式应保留事实：%+v", record)
	}
}

// Facts 是端口的读形状：与 Get 同一份判据，不存在时报 ok=false。
func TestFactsProjectsGet(t *testing.T) {
	table := NewTable("")
	table.NoteChat("s-1", true, false, "")
	table.NoteChat("s-1", false, false, "timeout")
	unread, failureKind, ok := table.Facts("s-1")
	if !ok || !unread || failureKind != "timeout" {
		t.Fatalf("Facts = (%v, %q, %v)", unread, failureKind, ok)
	}
	if _, _, ok := table.Facts("s-absent"); ok {
		t.Fatal("没有记录的会话不该报 ok")
	}
	var nilTable *Table
	if _, _, ok := nilTable.Facts("s-1"); ok {
		t.Fatal("nil 表不该报 ok")
	}
}

// Forget 幂等：没有事实时不再写第二份墓碑（hub 与宿主删除可能各报一次）。
func TestForgetIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session-status.jsonl")
	table := NewTable(path)
	if table.Forget("s-absent") {
		t.Fatal("没有事实的会话 Forget 不该报告变化")
	}
	table.NoteChat("s-1", true, false, "")
	table.NoteChat("s-1", false, false, "")
	if !table.Forget("s-1") {
		t.Fatal("有事实的会话 Forget 应报告变化")
	}
	if table.Forget("s-1") {
		t.Fatal("重复 Forget 不该再报告变化（幂等）")
	}
	if err := table.Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	tombstones := 0
	for _, line := range bytes.Split(data, []byte("\n")) {
		if bytes.Contains(line, []byte(`"deleted":true`)) {
			tombstones++
		}
	}
	if tombstones != 1 {
		t.Fatalf("墓碑行应恰好一条，实得 %d：%s", tombstones, data)
	}
}

// 宿主换代：ResetRunning 只清运行期事实，不动已落账的未读/失败。
func TestResetRunningKeepsPersistedFacts(t *testing.T) {
	table := NewTable("")
	table.NoteChat("s-1", true, false, "")
	if !table.Running("s-1") {
		t.Fatal("前置：运行期事实应为 true")
	}
	table.NoteChat("s-1", false, false, "")
	if table.Running("s-1") {
		t.Fatal("终态后运行期事实应为 false")
	}
	table.NoteChat("s-1", true, false, "")
	table.ResetRunning("s-1")
	if table.Running("s-1") {
		t.Fatal("ResetRunning 应清掉运行期事实")
	}
	record, ok := table.Get("s-1")
	if !ok || !record.Unread {
		t.Fatalf("ResetRunning 不得动已落账的未读事实：%+v ok=%v", record, ok)
	}
	var nilTable *Table
	nilTable.ResetRunning("s-1") // nil 安全
}

// nil 安全：未装配账本时所有入口都是空操作。
func TestNilTableIsSafe(t *testing.T) {
	var table *Table
	if table.NoteChat("s-1", true, false, "") {
		t.Fatal("nil 表不该报告变化")
	}
	if table.MarkViewed("s-1") || table.Forget("s-1") {
		t.Fatal("nil 表不该报告变化")
	}
	if err := table.Flush(); err != nil {
		t.Fatalf("nil 表 flush 不该报错: %v", err)
	}
	if _, ok := table.Get("s-1"); ok {
		t.Fatal("nil 表读不到行")
	}
}
