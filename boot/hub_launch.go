package boot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
)

// 本文件是 P3（`wi-p3-lru`）的**唤醒执行方**：把 `seelex-sessiond` 作为真进程拉起来。
//
// 为什么放在 boot 而不是 server 包里：application/hub/server 只认端口
// （apphub.HostLauncher），它不该知道"sessiond 二进制在哪、参数怎么拼"。真进程的
// 位置与参数属于装配层——放错地方会让 application 层长出一条到 os/exec 的依赖。

// SessiondLauncherOptions 是一次启动器装配的输入（全部由 hub 入口给）。
type SessiondLauncherOptions struct {
	// Binary 是 seelex-sessiond 的可执行文件路径（空则按环境变量/默认名字探测）。
	Binary string
	// StorePath 是数据根下的 sessions 目录（与 hub 的 --store-path 同一口径）。
	StorePath string
	// StateDir 是 install_id 派生根（必须与 hub 的 --state-dir 一致）。
	StateDir string
	// PipePath 覆盖默认管道（空则交给 sessiond 自己解析默认值）。
	PipePath string
	// Env 覆盖子进程环境（nil = 继承当前进程）。
	Env []string
	// Out / ErrOut 是子进程 stdout/stderr 的去处（nil = 丢弃：常驻进程的输出
	// 不该把 hub 的控制台刷满；排障时用日志文件）。
	Out    *os.File
	ErrOut *os.File
}

// SessiondLauncher 是 apphub.HostLauncher 的真进程实现。
type SessiondLauncher struct {
	opts SessiondLauncherOptions
}

var _ apphub.HostLauncher = (*SessiondLauncher)(nil)

// NewSessiondLauncher 装配启动器。Binary 为空时按 SEELEX_SESSIOND_BIN 环境变量、
// 再按"同目录下的 seelex-sessiond(.exe)"探测；两条都不成立就显式失败——
// 一个永远拉不起宿主的启动器，比"没有启动器"更难查。
func NewSessiondLauncher(opts SessiondLauncherOptions) (*SessiondLauncher, error) {
	opts.Binary = strings.TrimSpace(opts.Binary)
	if opts.Binary == "" {
		opts.Binary = strings.TrimSpace(os.Getenv("SEELEX_SESSIOND_BIN"))
	}
	if opts.Binary == "" {
		if self, err := os.Executable(); err == nil {
			candidate := filepath.Join(filepath.Dir(self), "seelex-sessiond"+exeSuffix())
			if _, statErr := os.Stat(candidate); statErr == nil {
				opts.Binary = candidate
			}
		}
	}
	if opts.Binary == "" {
		return nil, errors.New("boot: 找不到 seelex-sessiond（设 SEELEX_SESSIOND_BIN 或放到 hub 同目录）")
	}
	if _, err := os.Stat(opts.Binary); err != nil {
		return nil, fmt.Errorf("boot: seelex-sessiond 不可用（%s）: %w", opts.Binary, err)
	}
	return &SessiondLauncher{opts: opts}, nil
}

// Launch 起一个会话宿主进程并**立刻返回**（不等注册：注册是宿主的事，
// 板子据路由表判断"真的活了吗"，见 HubApp/server.Wake）。
func (l *SessiondLauncher) Launch(_ context.Context, request apphub.LaunchRequest) error {
	sessionID := strings.TrimSpace(request.SessionID)
	if sessionID == "" {
		return errors.New("boot: Launch 缺少 session_id")
	}
	args := []string{
		"--role=" + SessiondRoleSession,
		"--session-id=" + sessionID,
	}
	if l.opts.StorePath != "" {
		args = append(args, "--store="+l.opts.StorePath)
	}
	if l.opts.StateDir != "" {
		args = append(args, "--state-dir="+l.opts.StateDir)
	}
	if l.opts.PipePath != "" {
		args = append(args, "--pipe-path="+l.opts.PipePath)
	}
	command := exec.Command(l.opts.Binary, args...)
	if l.opts.Env != nil {
		command.Env = l.opts.Env
	}
	if l.opts.Out != nil {
		command.Stdout = l.opts.Out
	}
	if l.opts.ErrOut != nil {
		command.Stderr = l.opts.ErrOut
	}
	if err := command.Start(); err != nil {
		return fmt.Errorf("boot: 启动会话宿主失败（session=%s）: %w", sessionID, err)
	}
	// 不 Wait：宿主是常驻进程，hub 只负责把它交给操作系统（孤儿治理随 P6 的
	// Job Object）。这里必须 Reap 掉句柄，否则每个被淘汰的宿主都会留一个僵尸句柄。
	go func() { _ = command.Wait() }()
	return nil
}

// exeSuffix 返回平台可执行文件后缀（Windows 是 .exe）。
func exeSuffix() string {
	if filepath.Separator == '\\' {
		return ".exe"
	}
	return ""
}

// HubHostLauncher 是 hub 入口用的便捷装配：按 hub 的装配参数造一个启动器。
//
// 返回 nil 不报错：hub 可以"只能被驱动用、不能自己拉宿主"（例如手工起了宿主
// 的排障场景），此时唤醒会显式回 HOST_UNREACHABLE 而不是默默什么都不做。
func HubHostLauncher(opts HubOptions) apphub.HostLauncher {
	launcher, err := NewSessiondLauncher(SessiondLauncherOptions{
		Binary:    opts.SessiondBinary,
		StorePath: opts.StorePath,
		StateDir:  opts.StateDir,
		PipePath:  opts.PipePath,
	})
	if err != nil {
		fmt.Fprintf(orStdout(opts.Out), "宿主启动器：%v（本板不能唤醒已淘汰会话，turn.on 会显式回 HOST_UNREACHABLE）\n", err)
		return nil
	}
	fmt.Fprintf(orStdout(opts.Out), "宿主启动器：%s（唤醒走真进程，drain 后等待 host.register）\n",
		launcher.opts.Binary)
	return launcher
}

// orStdout 是"没有输出口就用 stdout"的小工具（与 RunHub 的取向一致）。
func orStdout(out interface{ Write([]byte) (int, error) }) interface{ Write([]byte) (int, error) } {
	if out == nil {
		return os.Stdout
	}
	return out
}
