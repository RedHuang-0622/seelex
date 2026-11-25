package hubapp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestSessiondLaunchLogAppendsAndRolls 验证启动日志的两条契约：
//  1. 追加不覆盖（多次写同一份文件内容累积）；
//  2. 跨天滚动：换日后的第一笔写进新文件，旧文件保持原样。
func TestSessiondLaunchLogAppendsAndRolls(t *testing.T) {
	root := t.TempDir()
	l := newSessiondLaunchLog(root)
	t.Cleanup(func() { _ = l.close() })

	day1 := time.Date(2026, 11, 7, 23, 59, 0, 0, time.Local)
	day2 := day1.Add(2 * time.Minute) // 跨过 0 点
	l.now = func() time.Time { return day1 }
	if err := l.open(); err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := l.Write([]byte("first\n")); err != nil {
		t.Fatalf("write day1: %v", err)
	}

	l.now = func() time.Time { return day2 }
	if _, err := l.Write([]byte("second\n")); err != nil {
		t.Fatalf("write day2: %v", err)
	}

	oldPath := filepath.Join(root, "runtime", "logs", "sessiond-launch-"+day1.Format("20060102")+".log")
	newPath := filepath.Join(root, "runtime", "logs", "sessiond-launch-"+day2.Format("20060102")+".log")
	oldBytes, err := os.ReadFile(oldPath)
	if err != nil {
		t.Fatalf("读旧日志 %s: %v", oldPath, err)
	}
	if string(oldBytes) != "first\n" {
		t.Fatalf("旧日志内容漂移：got %q", string(oldBytes))
	}
	newBytes, err := os.ReadFile(newPath)
	if err != nil {
		t.Fatalf("读新日志 %s: %v", newPath, err)
	}
	if string(newBytes) != "second\n" {
		t.Fatalf("新日志内容漂移：got %q", string(newBytes))
	}
}

// TestSessiondLaunchLogCreatesDirectory 验证 logs/ 目录缺失时按需创建
// （数据根已存在，logs/ 是启动日志自己的一层）。
func TestSessiondLaunchLogCreatesDirectory(t *testing.T) {
	root := t.TempDir()
	l := newSessiondLaunchLog(root)
	t.Cleanup(func() { _ = l.close() })
	if _, err := l.Write([]byte("lazy\n")); err != nil {
		t.Fatalf("lazy write: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(root, "runtime", "logs"))
	if err != nil {
		t.Fatalf("logs/ 未创建: %v", err)
	}
	if len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), "sessiond-launch-") {
		t.Fatalf("logs/ 内容不符: %v", entries)
	}
}
