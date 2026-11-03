package supervisor

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// 本文件是**关机级联**：顺序固定（宿主先退、板子后退），每步有界，超时才强杀，且留痕。
//
// 顺序的理由（主文档 §8.6）：先请板子把宿主收干净，再等宿主进程退出，最后才收板子。
// 反过来会得到"板子已经声明关了、宿主还在往它写"——那正是"退了一半"。
//
// 它只发**一条**动作（board.shutdown）：板上有哪些宿主的全集 owner 是板（路由表 + lease），
// 编排面不该自己算一份下发顺序；编排面负责的是"动作之后按进程事实收尾"。

// Cascade 收掉整台机器。
func (s *Supervisor) Cascade(ctx context.Context, mode Mode, timeout time.Duration) (Report, error) {
	report := Report{}
	if mode != ModeDrain && mode != ModeForce {
		return report, fmt.Errorf("%w: %q", ErrUnknownMode, mode)
	}
	if timeout <= 0 {
		timeout = s.opts.ShutdownTimeout
	}
	order := Order{Action: ActionBoardShutdown, Mode: mode, TimeoutMS: int(timeout.Milliseconds())}
	if err := s.opts.Driver.Send(ctx, order); err != nil {
		// 不致命：宿主可能已经不在，后面的"等进程退出"会如实给出结论。
		s.logf("收尾：board.shutdown(mode=%s) 没能发出（%v）；继续按进程退出判定", mode, err)
	}
	var failures []error
	for _, entry := range s.scene.entries() {
		killed, err := s.reap(entry.SessionID, entry.PID, timeout)
		if killed {
			report.Killed = append(report.Killed, entry.SessionID)
		}
		if err != nil {
			failures = append(failures, err)
		}
	}
	if s.opts.HubPID > 0 {
		killed, err := s.reap("board", s.opts.HubPID, timeout)
		if killed {
			report.Killed = append(report.Killed, "board")
		}
		if err != nil {
			failures = append(failures, err)
		}
	}
	// 台账清空：下一次开机从干净的地面开始（否则会把别人的 pid 当自己的现场）。
	if err := s.scene.clear(); err != nil {
		failures = append(failures, err)
	}
	return report, errors.Join(failures...)
}

// reap 收一个 pid：已经退出就直接过；到点没退才强杀，并**留痕**（"被兜底杀掉"必须可查）。
func (s *Supervisor) reap(label string, pid int, timeout time.Duration) (bool, error) {
	if pid <= 0 {
		return false, nil
	}
	process := s.opts.Process(pid)
	if process == nil || !process.Alive() {
		s.logf("收尾：%s pid=%d 已不在", label, pid)
		return false, nil
	}
	if s.waitExit(process, timeout) {
		s.logf("收尾：%s pid=%d 已自行退出", label, pid)
		return false, nil
	}
	s.logf("收尾：%s pid=%d 在 %s 内没有退出 → 强杀（这一条是兜底证据）", label, pid, timeout)
	if err := process.Kill(); err != nil {
		return true, fmt.Errorf("supervisor: 强杀 %s pid=%d 失败: %w", label, pid, err)
	}
	if !s.waitExit(process, 2*time.Second) {
		return true, fmt.Errorf("supervisor: 强杀 %s pid=%d 之后进程仍未退出", label, pid)
	}
	return true, nil
}
