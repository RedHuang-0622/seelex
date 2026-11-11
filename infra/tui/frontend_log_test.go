package main

// frontend_log_test.go —— TUI 组合根日志出口的三态判据（P2 修复）。
//
// 根因：组合根显式把日志链接到 os.Stderr，而 TUI 终端循环跑在
// tea.WithAltScreen() 下——驱动帧日志与 hub/sessiond 子进程输出直写同一
// 终端缓冲，每行把已画帧上顶，流式回合期间帧底（输入框 + 快捷栏）被持续
// 滚动的日志占据。修复判据：TUI 链路的 Out 落数据根
// logs/tui-frontend-<YYYYMMDD>.log（与 sessiond-launch-<日>.log 同族）；
// 数据根不可得或打开失败时退 io.Discard；任何情况下不得指回
// os.Stderr / os.Stdout（altscreen 下直写 tty 必冲帧）。

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestTUIFrontendOutWritesToDailyFile 数据根可得：出口落
// <数据根>/logs/tui-frontend-<日>.log，且绝不是 *os.File（不得直写终端）。
func TestTUIFrontendOutWritesToDailyFile(t *testing.T) {
	root := t.TempDir()
	out, closeLog := tuiFrontendOut(filepath.Join(root, "sessions"), time.Now)
	defer closeLog()
	if _, ok := out.(*os.File); ok {
		t.Fatal("TUI 日志出口不得是 *os.File（含 stderr/stdout，altscreen 下直写必冲帧）")
	}
	if out == io.Discard {
		t.Fatal("数据根可得时出口应落日志文件，而不是 io.Discard")
	}
	if _, err := io.WriteString(out, "帧日志一行\n"); err != nil {
		t.Fatalf("写出帧日志失败: %v", err)
	}
	closeLog()
	data, err := os.ReadFile(filepath.Join(root, "logs",
		"tui-frontend-"+time.Now().Format("20060102")+".log"))
	if err != nil {
		t.Fatalf("读取 TUI 前端日志失败: %v", err)
	}
	if !strings.Contains(string(data), "帧日志一行") {
		t.Fatalf("日志文件内容缺失: %q", data)
	}
}

// TestTUIFrontendOutDiscardsWithoutDataRoot store flag 缺失（空串）：
// 退 io.Discard，绝不退回 stderr/stdout。
func TestTUIFrontendOutDiscardsWithoutDataRoot(t *testing.T) {
	out, closeLog := tuiFrontendOut("", time.Now)
	defer closeLog()
	if out != io.Discard {
		t.Fatalf("数据根不可得时必须退 io.Discard，拿到 %T", out)
	}
}

// TestTUIFrontendOutDiscardsOnOpenFailure 打开失败（数据根父级是普通文件，
// 建不了 logs/）：同样退 io.Discard。
func TestTUIFrontendOutDiscardsOnOpenFailure(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker-file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatalf("准备阻塞文件失败: %v", err)
	}
	out, closeLog := tuiFrontendOut(filepath.Join(blocker, "sessions"), time.Now)
	defer closeLog()
	if out != io.Discard {
		t.Fatalf("打开失败时必须退 io.Discard，拿到 %T", out)
	}
}

// TestTUIFrontendOutRollsByDay 跨天滚动：同一次进程内跨天写入落两份日志。
func TestTUIFrontendOutRollsByDay(t *testing.T) {
	root := t.TempDir()
	day1 := time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)
	clock := day1
	out, closeLog := tuiFrontendOut(filepath.Join(root, "sessions"),
		func() time.Time { return clock })
	if _, err := io.WriteString(out, "第一天\n"); err != nil {
		t.Fatalf("第一天的写入失败: %v", err)
	}
	clock = clock.Add(24 * time.Hour)
	if _, err := io.WriteString(out, "第二天\n"); err != nil {
		t.Fatalf("第二天的写入失败: %v", err)
	}
	closeLog()
	entries, err := os.ReadDir(filepath.Join(root, "logs"))
	if err != nil {
		t.Fatalf("读取日志目录失败: %v", err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
		data, err := os.ReadFile(filepath.Join(root, "logs", entry.Name()))
		if err != nil {
			t.Fatalf("读取 %s 失败: %v", entry.Name(), err)
		}
		if !strings.Contains(string(data), "第") {
			t.Fatalf("%s 内容缺失: %q", entry.Name(), data)
		}
	}
	if len(names) != 2 {
		t.Fatalf("跨天应滚动出两份日志，拿到 %v", names)
	}
}
