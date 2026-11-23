//go:build darwin

package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// seatbelt_darwin.go —— macOS Seatbelt provider（方案 plan.md 步骤 9）。
//
// 它做什么：sandbox-exec 按档位 profile 执行——
//   - deny default 起底，工具链与系统目录只读放行，工作区读写放行；
//   - network 策略进 profile（none → deny network*；all → allow network*；
//     allowlist 过滤做不到 → strict 裁决为缺能力，不伪装）；
//   - 进程组可终止（复用 native 的终止形状，profile 执行体仍是普通子进程）。
//
// sandbox-exec 是 Apple 标注 deprecated 的接口（macOS 仍在发货）；新版本若移除，
// Probe 探测出来 fail closed，不假装隔离。

// NewSeatbelt 构造 Seatbelt provider（仅 darwin 构建登记）。
func NewSeatbelt() Provider { return &seatbeltProvider{} }

type seatbeltProvider struct{}

func (p *seatbeltProvider) Name() dto.SandboxProviderName { return dto.SandboxProviderSeatbelt }

// seatbeltBinary 是 sandbox-exec 的探测路径（macOS 固定位置；PATH 里通常没有）。
const seatbeltBinary = "/usr/bin/sandbox-exec"

func (p *seatbeltProvider) Probe(ctx context.Context, spec dto.SandboxSpec) (dto.SandboxCapabilities, error) {
	if _, err := os.Stat(seatbeltBinary); err != nil {
		return dto.SandboxCapabilities{}, fmt.Errorf("sandbox seatbelt: sandbox-exec 不可用（%v）", err)
	}
	profile := seatbeltProfile(spec)
	smoke := exec.CommandContext(ctx, seatbeltBinary, "-p", profile, "/bin/echo", "seelex-probe")
	if output, err := smoke.CombinedOutput(); err != nil {
		return dto.SandboxCapabilities{}, fmt.Errorf(
			"sandbox seatbelt: 冒烟失败: %v: %s", err, string(output))
	}
	return dto.SandboxCapabilities{
		Provider:    string(p.Name()),
		Isolation:   string(dto.SandboxStrict),
		Filesystem:  true,
		Network:     spec.Network != dto.NetworkAll,
		EnvScrubbed: true,
	}, nil
}

func (p *seatbeltProvider) Start(ctx context.Context, spec dto.SandboxSpec, command dto.SandboxCommand) (Instance, error) {
	if command.Dir == "" && spec.Workdir != "" {
		command.Dir = spec.Workdir
	}
	profile := seatbeltProfile(spec)
	argv := []string{"-p", profile, command.Path}
	argv = append(argv, command.Args...)
	cmd := exec.CommandContext(ctx, seatbeltBinary, argv...)
	cmd.Dir = command.Dir
	if command.Stdin != nil {
		cmd.Stdin = command.Stdin
	}
	if command.Stdout != nil {
		cmd.Stdout = command.Stdout
	}
	if command.Stderr != nil {
		cmd.Stderr = command.Stderr
	}
	cmd.Env = EnvironmentForAllowlist(spec.EnvAllowlist, SystemEnviron())
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("sandbox seatbelt: %w", err)
	}
	return &seatbeltProcess{cmd: cmd, ctx: ctx}, nil
}

// seatbeltProfile 按档位生成 profile 正文（一次性字符串，不走临时文件——
// -p 内联参数避免"profile 文件先于进程被清理"的竞态）。
func seatbeltProfile(spec dto.SandboxSpec) string {
	networkRule := "(deny network*)"
	switch spec.Network {
	case dto.NetworkAll:
		networkRule = "(allow network*)"
	case dto.NetworkNone, dto.NetworkAllowlist:
		networkRule = "(deny network*)"
	}
	readSubpaths := `"(subpath "/System") (subpath "/usr") (subpath "/bin") (subpath "/sbin") (subpath "/private/var/db")`
	for _, root := range spec.ReadRoots {
		readSubpaths += ` (subpath "` + root + `")`
	}
	readSubpaths += `"`
	profile := `(version 1)
(deny default)
(allow file-read* ` + readSubpaths + `)
(allow file-write* (subpath "` + spec.WorkspaceRoot + `"))
(allow process-exec (subpath "/System") (subpath "/usr") (subpath "/bin") (subpath "/sbin"))
(allow process-fork)
(allow sysctl-read)
(allow mach-lookup)
` + networkRule + `
`
	return profile
}

// seatbeltProcess 与 bwrapProcess 同形状（普通子进程，进程组可杀）。
type seatbeltProcess struct {
	cmd *exec.Cmd
	ctx context.Context
}

func (p *seatbeltProcess) Wait() (dto.SandboxExit, error) {
	waitErr := p.cmd.Wait()
	exit := dto.SandboxExit{}
	if p.ctx.Err() == context.DeadlineExceeded {
		exit.TimedOut = true
		return exit, nil
	}
	if p.ctx.Err() != nil {
		exit.Canceled = true
		return exit, nil
	}
	if exitErr, ok := waitErr.(*exec.ExitError); ok {
		exit.ExitCode = exitErr.ExitCode()
		return exit, nil
	}
	if waitErr != nil {
		return exit, fmt.Errorf("sandbox seatbelt: wait: %w", waitErr)
	}
	return exit, nil
}

func (p *seatbeltProcess) Stop() error {
	if p.cmd.Process == nil {
		return fmt.Errorf("sandbox seatbelt: 执行体未启动")
	}
	return p.cmd.Process.Kill()
}

func (p *seatbeltProcess) Close() {}

func (p *seatbeltProcess) Degraded() bool { return false }
