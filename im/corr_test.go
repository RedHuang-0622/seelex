package im

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// corr_test.go —— R-D2 的驱动层判据：平台消息 id 跨重启持久去重。
func TestCorrLedgerSeenMarkAndRestart(t *testing.T) {
	stateDir := t.TempDir()
	ledger, err := NewCorrLedger(stateDir, TelegramPlatform)
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	if ledger.Seen("42") {
		t.Fatal("空账本不应报已见")
	}
	if err := ledger.Mark("42"); err != nil {
		t.Fatalf("mark: %v", err)
	}
	if !ledger.Seen("42") {
		t.Fatal("Mark 后应已见")
	}
	if err := ledger.Mark("42"); err != nil {
		t.Fatal("重复 Mark 应幂等")
	}
	if err := ledger.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// 重启（新实例读同一文件）：已见 corr 必须还在——这就是 R-D2 的"跨重启"。
	reopened, err := NewCorrLedger(stateDir, TelegramPlatform)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	if !reopened.Seen("42") {
		t.Fatal("重启后 corr 丢失（账本没有持久化）")
	}
	if reopened.Seen("43") {
		t.Fatal("未记过的 corr 被误判已见")
	}
}

func TestCorrLedgerCrashTailSkipped(t *testing.T) {
	stateDir := t.TempDir()
	ledger, err := NewCorrLedger(stateDir, TelegramPlatform)
	if err != nil {
		t.Fatal(err)
	}
	if err := ledger.Mark("a"); err != nil {
		t.Fatal(err)
	}
	_ = ledger.Close()
	// 模拟崩溃残尾：末尾半行。
	file, _ := os.OpenFile(filepath.Join(stateDir, "im", "corr-"+TelegramPlatform+".jsonl"), os.O_WRONLY|os.O_APPEND, 0o600)
	_, _ = file.WriteString(`{"key":"crash`)
	_ = file.Close()
	reopened, err := NewCorrLedger(stateDir, TelegramPlatform)
	if err != nil {
		t.Fatalf("残尾不应导致打开失败: %v", err)
	}
	defer reopened.Close()
	if !reopened.Seen("a") {
		t.Fatal("已确认的 corr 因残尾丢失")
	}
	if reopened.Seen("crash") {
		t.Fatal("残尾被当成已确认 corr")
	}
}

func TestCorrLedgerRejectsEmptyKey(t *testing.T) {
	ledger, err := NewCorrLedger(t.TempDir(), TelegramPlatform)
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	if err := ledger.Mark("  "); err == nil {
		t.Fatal("空 corr 应拒绝记账（平台消息 id 缺失 = 拒绝，不静默）")
	}
	if !strings.Contains(ledger.path, "corr-"+TelegramPlatform) {
		t.Fatalf("账本路径不符合平台分文件惯例：%s", ledger.path)
	}
}
