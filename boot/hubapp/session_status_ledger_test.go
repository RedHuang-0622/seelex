package hubapp

// session_status_ledger_test.go —— F4 红测 2：hub 冷启动读回盘上事实 / 落盘路径唯一。

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	sessionstatus "github.com/RedHuang-0622/seelex/store/sessionstatus"
)

// 冷启动重建：盘上已有的未读/失败事实必须在第一条 session.list 之前被读回。
func TestSessionStatusLedgerLoadsPersistedFacts(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "sessions")
	if err := os.MkdirAll(storePath, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	path := filepath.Join(storePath, sessionstatus.FileName)
	line := `{"session_id":"s-persisted","unread":true,"failure_kind":"timeout","updated_at":"2026-12-10T00:00:00Z"}` + "\n"
	if err := os.WriteFile(path, []byte(line), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}

	ledger := newSessionStatusLedger(storePath, io.Discard)
	if ledger.Path() != path {
		t.Fatalf("账本路径 = %q，期望 %q（数据根 + 唯一文件名）", ledger.Path(), path)
	}
	unread, failureKind, known := ledger.Facts("s-persisted")
	if !known || !unread || failureKind != "timeout" {
		t.Fatalf("冷启动未读回事实：(%v, %q, %v)", unread, failureKind, known)
	}
}

// 写入后重启：新账本读回同一份事实（hub 是唯一写者，格式不变）。
func TestSessionStatusLedgerSurvivesRestart(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "sessions")
	first := newSessionStatusLedger(storePath, io.Discard)
	first.NoteChat("s-restart", true, false, "")
	if !first.NoteChat("s-restart", false, false, "quota_exhausted") {
		t.Fatal("前置：真终态转换应改账本")
	}
	if err := first.Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}

	second := newSessionStatusLedger(storePath, io.Discard)
	unread, failureKind, known := second.Facts("s-restart")
	if !known || !unread || failureKind != "quota_exhausted" {
		t.Fatalf("重启后事实丢失：(%v, %q, %v)", unread, failureKind, known)
	}
}

// 没有数据根 = 纯内存：不写盘，但事实仍在（不因为没有存储目录就假装没有）。
func TestSessionStatusLedgerWithoutStorePathIsMemoryOnly(t *testing.T) {
	ledger := newSessionStatusLedger("", io.Discard)
	if ledger.Path() != "" {
		t.Fatalf("无数据根时不应绑定文件：%q", ledger.Path())
	}
	ledger.NoteChat("s-mem", true, false, "")
	if !ledger.NoteChat("s-mem", false, false, "") {
		t.Fatal("内存账本也应执行判据")
	}
	if unread, _, known := ledger.Facts("s-mem"); !known || !unread {
		t.Fatalf("内存账本应保留事实：(%v, %v)", unread, known)
	}
	if err := ledger.Flush(); err != nil {
		t.Fatalf("内存账本 flush 不应报错: %v", err)
	}
}

// 编译期断言（装配点）：账本实现满足板侧端口——端口/方法签名漂移会在这里红。
var _ apphub.SessionStatusLedger = (*sessionstatus.Table)(nil)
