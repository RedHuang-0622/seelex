package hubapp

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// 本文件是 sessiond 启动观测（冷启动分段探针）的落盘面：把宿主子进程的
// stdout/stderr 收进数据根下的日志，让"进程启动 → 装配各阶段 → host.register"
// 的真实分段耗时在 GUI 分发路径上拿得着（此前 SessiondLauncherOptions.Out/ErrOut
// 是 nil，宿主的回显与探针行全被丢弃）。
//
// 落点：`<dataRoot>/runtime/logs/sessiond-launch-<YYYYMMDD>.log`（按天滚动）。
// runtime/logs/ 属于进程瞬态运行日志：本文件只有"追加"这一个动作，**没有任何清理/轮转删除逻辑**。

// sessiondLaunchLog 是按天滚动的追加日志（唯一写者是 hub 进程自己）。
//
// 为什么是"hub 单写者"而不是"子进程各写各的"：SessiondLauncherOptions.Out/ErrOut
// 交给 os/exec 后，子进程输出经管道由 hub 的拷贝 goroutine 写入本 writer——
// 同一时刻只有 hub 一个进程在写这个文件，不存在 Windows 下多进程交叉写坏的问题。
// sessiond 与 subsession 子进程各自 stderr 里的探针行（boot/sessiondapp 的
// probeStage）沿同一根管道汇进同一份日志。
type sessiondLaunchLog struct {
	dir string
	// now 可注入（测试用）；nil 用 time.Now。
	now func() time.Time

	mu  sync.Mutex
	day string
	f   *os.File
}

// newSessiondLaunchLog 把日志建在 `<dataRoot>/runtime/logs/` 下。
func newSessiondLaunchLog(dataRoot string) *sessiondLaunchLog {
	return &sessiondLaunchLog{
		dir: filepath.Join(dataRoot, "runtime", "logs"),
		now: time.Now,
	}
}

// open 先把"今天"那份日志打开（装配点做一次可行性探测：目录建不了/文件打不开
// 就当场报给 hub 控制台，而不是让每条观测行静默丢失）。
func (l *sessiondLaunchLog) open() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rollLocked(l.dayOf())
}

// Write 追加一段输出；跨天时先滚到新文件再写。
func (l *sessiondLaunchLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.rollLocked(l.dayOf()); err != nil {
		return 0, err
	}
	return l.f.Write(p)
}

// close 关掉当前句柄（幂等）。hub 常驻期间不主动调它；测试收尾用。
func (l *sessiondLaunchLog) close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f, l.day = nil, ""
	return err
}

func (l *sessiondLaunchLog) dayOf() string {
	return l.now().Format("20060102")
}

// rollLocked 在 day 变化时关旧开新（调用方必须已持锁）。
func (l *sessiondLaunchLog) rollLocked(day string) error {
	if l.f != nil && l.day == day {
		return nil
	}
	if l.f != nil {
		_ = l.f.Close()
		l.f = nil
	}
	if err := os.MkdirAll(l.dir, 0o700); err != nil {
		return fmt.Errorf("boot: 建 sessiond 启动日志目录 %s 失败: %w", l.dir, err)
	}
	f, err := os.OpenFile(filepath.Join(l.dir, "sessiond-launch-"+day+".log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("boot: 打开 sessiond 启动日志（%s）失败: %w", l.dir, err)
	}
	l.f, l.day = f, day
	return nil
}
