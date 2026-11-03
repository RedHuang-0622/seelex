package supervisor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// 本文件是**开机编排**：板子可用 → 扫描会话目录 → 逐会话建现场（幂等）→ 落台账。
//
// 失败分级（C10：关键模块失败不许继续跑，边缘模块失败不许什么都不说）：
//   - 板子不可用 = 关键失败：整次开机在这里返回，不进会话扫描；
//   - 单会话建不起来 = 会话级失败：该会话回退干净（进程杀掉、台账不留痕），
//     其余会话照常（一次开机不该被一个坏会话拖住全部），最后汇总成一个错误。
//
// 台账在任何情况下都会尝试落盘：成功建起来的那部分必须记住，否则下一次开机会重复建现场。

// Boot 是开机编排入口。
func (s *Supervisor) Boot(ctx context.Context) (Report, error) {
	report := Report{}
	if err := s.opts.Driver.Ready(ctx); err != nil {
		return report, fmt.Errorf("%w: %v", ErrBoardUnavailable, err)
	}
	scan, err := ScanSessions(s.opts.SessionsRoot)
	if err != nil {
		return report, err
	}
	for _, failure := range scan.Failures {
		// 坏目录不致命（一条坏目录不该拦住整次开机），但必须出声。
		s.logf("扫描：跳过 %s（%s）", failure.Path, failure.Reason)
	}
	var failures []error
	for _, session := range scan.Sessions {
		if ctxErr := ctx.Err(); ctxErr != nil {
			failures = append(failures, ctxErr)
			break
		}
		report.Scanned = append(report.Scanned, session.ID)
		spawned, ensureErr := s.EnsureSession(ctx, session.ID)
		switch {
		case ensureErr != nil:
			failures = append(failures, ensureErr)
		case spawned:
			report.Spawned = append(report.Spawned, session.ID)
		default:
			report.Reused = append(report.Reused, session.ID)
		}
	}
	if saveErr := s.scene.save(); saveErr != nil {
		failures = append(failures, saveErr)
	}
	return report, errors.Join(failures...)
}

// EnsureSession 保证"这个会话有人在承载"，返回是否**新建了现场**。
//
// 两条幂等判据（任一成立就什么都不做）：①台账里的 pid 还活着；②板上已有承载行。
// 都不成立才建现场：起宿主 → 有界等它注册 → 记账。注册超时 = 回退（杀进程 + 台账不留痕），
// 因为"退一半"（进程活着但没人知道它承载谁）比没起更坏。
//
// 这里**不发"建会话"这类动作**：开机的对象是**盘上已经有**的会话，索引行由板自己
// 在冷启动重建；编排面再发一次只会得到"已存在"的错误，不会带来任何现场。
func (s *Supervisor) EnsureSession(ctx context.Context, sessionID string) (bool, error) {
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return false, ErrNoSessionID
	}
	if s.opts.Launcher == nil {
		return false, ErrNoLauncher
	}
	if pid := s.scene.pidOf(id); pid > 0 && s.alive(pid) {
		s.logf("会话 %s：台账里的 pid=%d 还活着，跳过（幂等）", id, pid)
		return false, nil
	}
	presence, ok, err := s.opts.Driver.Presence(ctx, id)
	if err != nil {
		// 读不通不等于"没人承载"：带着这个猜测去起第二个宿主，正是本包最不该做的事。
		return false, fmt.Errorf("supervisor: 读 %s 的承载回执失败（fail-closed，不建第二个现场）: %w", id, err)
	}
	if ok {
		s.scene.record(id, presence.PID, s.opts.Now())
		s.logf("会话 %s：板上已有承载（pid=%d phase=%s），跳过（幂等）", id, presence.PID, presence.Phase)
		return false, nil
	}
	process, err := s.opts.Launcher.SpawnHost(ctx, id)
	if err != nil {
		return false, fmt.Errorf("supervisor: 起 %s 的会话宿主失败: %w", id, err)
	}
	if err := s.waitRegistered(ctx, id); err != nil {
		return false, s.rollback(id, process, err)
	}
	s.scene.record(id, process.PID(), s.opts.Now())
	if err := s.scene.save(); err != nil {
		// 记不住台账 = 下一次开机可能重复建现场：这条必须报，不许当"反正起来了"。
		return true, err
	}
	s.logf("会话 %s：已建现场（pid=%d）", id, process.PID())
	return true, nil
}

// waitRegistered 有界等这个会话在板上出现承载行（注册的判据只认板，不认 PID 占用）。
func (s *Supervisor) waitRegistered(ctx context.Context, sessionID string) error {
	deadline := s.opts.Now().Add(s.opts.HostReadyTimeout)
	for {
		presence, ok, err := s.opts.Driver.Presence(ctx, sessionID)
		if err == nil && ok && presence.SessionID == sessionID {
			return nil
		}
		if s.opts.Now().After(deadline) {
			if err != nil {
				return fmt.Errorf("%w（等了 %s，session=%s，最后一次读回执失败：%v）",
					ErrHostNotRegistered, s.opts.HostReadyTimeout, sessionID, err)
			}
			return fmt.Errorf("%w（等了 %s，session=%s）", ErrHostNotRegistered, s.opts.HostReadyTimeout, sessionID)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(s.opts.PollInterval):
		}
	}
}

// rollback 回退一个建不起来的现场：杀掉刚起的进程、台账不留痕。
//
// 为什么杀：注册超时的宿主会一直重试注册、占着这个会话的写权；留着它，
// 下一次开机就会看到"板上有承载行"从而跳过——现场永远停在坏的那个上。
func (s *Supervisor) rollback(sessionID string, process Process, cause error) error {
	s.scene.forget(sessionID)
	failures := []error{cause}
	if process != nil {
		if err := process.Kill(); err != nil {
			failures = append(failures, fmt.Errorf("回退：杀 pid=%d 失败: %w", process.PID(), err))
		} else {
			s.logf("会话 %s：注册失败，已回退（pid=%d 杀掉）", sessionID, process.PID())
		}
	}
	if err := s.scene.save(); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}
