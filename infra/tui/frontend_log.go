package main

// frontend_log.go —— TUI 组合根的**日志出口**（P2 修复：TUI 事件日志挤占帧底）。
//
// 根因：组合根曾显式把日志链接到 os.Stderr，而 TUI 终端循环跑在
// tea.WithAltScreen()（tui_loop.go）下——驱动帧日志（tui.DriverClient.logf，
// 每条线上事件 ≥1 行）与 hub/sessiond 子进程输出（supervisor 的
// command.Stdout/Stderr）直写同一终端缓冲，每行把已画帧上顶，流式回合期间
// 帧底（输入框 + 快捷栏）被持续滚动的日志占据。
//
// 修复：TUI 产物链路的日志 Out 全部落数据根下的
// `logs/tui-frontend-<YYYYMMDD>.log`（按天滚动，与 sessiond-launch-<日>.log
// 同族命名）。数据根不可得（-store 缺失）或打开失败时退 io.Discard——
// **任何情况下不得退回 os.Stderr / os.Stdout**（altscreen 下直写 tty 必冲帧）。
//
// 为什么像却不并（防后人误并）：boot/hubapp 的 sessiondLaunchLog 是 hub 域的
// 私有落盘面（未导出；单写者 = hub 进程，子进程输出经管道汇入），本包不认识
// 它，也不许为复用去改 boot/hubapp 的公开面——两域的写者、落点与错误语义
// 各自独立，按天滚动的同名约定是**家族命名**，不是同一份判据。

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// tuiFrontendLog 是 TUI 前端进程的按天滚动追加日志（单写者 = TUI 前端进程
// 自己；logs/ 在用户数据区，本文件只有"追加"这一个动作，没有清理/轮转删除）。
type tuiFrontendLog struct {
	dir string
	// now 可注入（测试用）；nil 用 time.Now。
	now func() time.Time

	mu  sync.Mutex
	day string
	f   *os.File
}

// tuiFrontendOut 是日志出口的唯一装配点：数据根取 store 路径的父目录
// （与 hub 侧 sessiond-launch 日志的取法同一口径），出口 = 按天滚动的日志
// 文件；store 缺失或打开失败退 io.Discard。返回的 close 由组合根持有并在
// 进程退出前调用（幂等）。
func tuiFrontendOut(storePath string, now func() time.Time) (io.Writer, func()) {
	if strings.TrimSpace(storePath) == "" {
		return io.Discard, func() {}
	}
	log := &tuiFrontendLog{
		dir: filepath.Join(filepath.Dir(filepath.Clean(storePath)), "logs"),
		now: now,
	}
	// 装配点做一次可行性探测：目录建不了/文件打不开就当场降级，而不是让
	// 每条帧日志静默丢进一个写不进的句柄。
	if err := log.open(); err != nil {
		return io.Discard, func() {}
	}
	return log, log.close
}

// open 打开"今天"那份日志（调用方持装配点；Write 内部会跨天重开）。
func (l *tuiFrontendLog) open() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.now == nil {
		l.now = time.Now
	}
	return l.rollLocked(l.dayOf())
}

// Write 追加一段输出；跨天时先滚到新文件再写。
func (l *tuiFrontendLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.rollLocked(l.dayOf()); err != nil {
		return 0, err
	}
	return l.f.Write(p)
}

// close 关掉当前句柄（幂等）。组合根在进程退出前调用；日常写入不关。
func (l *tuiFrontendLog) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return
	}
	_ = l.f.Close()
	l.f, l.day = nil, ""
}

func (l *tuiFrontendLog) dayOf() string {
	return l.now().Format("20060102")
}

// rollLocked 在 day 变化时关旧开新（调用方必须已持锁）。
func (l *tuiFrontendLog) rollLocked(day string) error {
	if l.f != nil && l.day == day {
		return nil
	}
	if l.f != nil {
		_ = l.f.Close()
		l.f = nil
	}
	if err := os.MkdirAll(l.dir, 0o700); err != nil {
		return fmt.Errorf("tui: 建 TUI 前端日志目录 %s 失败: %w", l.dir, err)
	}
	f, err := os.OpenFile(filepath.Join(l.dir, "tui-frontend-"+day+".log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("tui: 打开 TUI 前端日志（%s）失败: %w", l.dir, err)
	}
	l.f, l.day = f, day
	return nil
}
