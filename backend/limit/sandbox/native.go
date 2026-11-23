package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"

	security "github.com/RedHuang-0622/seelex/backend/limit/gate"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/winhide"
)

// native.go —— cwd_gate 策略 provider（历史默认的诚实形态）。
//
// 它做什么：项目 cwd 门禁 + 凭据环境清洗 + 整棵进程树可终止（Windows Job Object /
// POSIX 进程组）。它**不做什么**：不做 OS 级文件/网络隔离——进程自身仍可读写越界
// 文件、访问网络。SandboxCapabilities.Filesystem/Network 恒为 false，Degraded=true
// 并写明原因，这是"诚实迁移"的一半：执行链现在必经沙箱端口，另一半（真实隔离）
// 由平台 provider（restricted / bwrap / seatbelt）按能力提供。
//
// 进程树装配判据 2026-11-20 从 backend/tool/registry 的 newProcessTreeCommand 下沉：
//   - exec.CommandContext 的默认取消只杀直接子进程，孙进程照活——Job / 进程组覆盖
//     整棵树（实测 taskkill /T 杀不到 MSYS fork 出来的孙进程链，见 gate 的注释）；
//   - WaitDelay 兜底：孙进程握着输出管道时，收尾仍能在预算内返回；
//   - Args[0] 与解析后的 Path 对齐（Windows 恰好一致、Linux 不一致的历史缝）。
// 同步链（bash）与后台链（bash_bg）现在都经 ExecutionGateway 到这里，装配仍只有一份。

// NewNative 构造 cwd_gate provider。
func NewNative() Provider { return &nativeProvider{} }

// NewProcessTreeFactory 是"Job 建不出来"退化路径的注入缝（只为可测性：真机上
// Job 建得出来，走不到那一步；`&security.ProcessTree{}` 就是"Job 没建成"的真实
// 形态）。生产路径与既有用例都不碰它——它是**一处引用**，不是第二份装配。
var NewProcessTreeFactory = security.NewProcessTree

// nativeWaitDelay 只兜一件事：孙进程继承了写端管道时，cmd.Wait 会一直等管道
// 关闭。它不是"多久算卡死"的判据——终止请求发出后进程死活由 Wait 的返回说话。
// （2026-11-20 从 registry 的 asyncWaitDelay 收拢：进程树装配的家在这里，
// 这个兜底值就只写这一份。）
const nativeWaitDelay = 5 * time.Second

type nativeProvider struct{}

// Name 是 provider 的稳定名。
func (p *nativeProvider) Name() dto.SandboxProviderName { return dto.SandboxProviderNative }

// Probe 报告实际能力：cwd 门禁 + 环境清洗 + 进程树可终止。文件/网络**不隔离**。
func (p *nativeProvider) Probe(_ context.Context, _ dto.SandboxSpec) (dto.SandboxCapabilities, error) {
	return dto.SandboxCapabilities{
		Provider:    string(p.Name()),
		Isolation:   string(dto.SandboxCWDGate),
		EnvScrubbed: true,
		Degraded:    true,
		Reason:      "cwd_gate 策略：项目 cwd 门禁 + 凭据清洗，非 OS 级隔离（文件/网络未限制）",
	}, nil
}

// Start 构造隔离后的执行命令并启动。
//
// 进程树装配（本 provider 是它的**唯一生产点**，见文件头注）：
//   - ConfigureProcessTree 让执行体自成进程组 / 进 Job（否则杀不到孙进程）；
//   - cmd.Cancel 把 ctx 到点的默认"只杀直接子进程"换成整组终止；
//   - WaitDelay 兜底：孙进程握管道而终止实现失效时，收尾仍能在预算内返回；
//   - Args[0] 与解析后的 Path 对齐（不留"Windows 恰好一致、Linux 不一致"的平台差）。
func (p *nativeProvider) Start(ctx context.Context, spec dto.SandboxSpec, command dto.SandboxCommand) (Instance, error) {
	if command.Dir == "" && spec.Workdir != "" {
		command.Dir = spec.Workdir
	}
	tree := NewProcessTreeFactory()
	cmd := exec.CommandContext(ctx, command.Path, command.Args...)
	winhide.Apply(cmd)
	cmd.Dir = command.Dir
	security.ConfigureHiddenCommand(cmd)
	security.ConfigureProcessTree(cmd)
	cmd.Cancel = func() error { return tree.Terminate() }
	cmd.WaitDelay = nativeWaitDelay
	cmd.Env = EnvironmentForAllowlist(spec.EnvAllowlist, SystemEnviron())
	// stdin 数据：与命令正文正交（命令走 argv/脚本，数据走管道）。不给数据时不设
	// Stdin——空管道会让交互式命令立即 EOF。
	if command.Stdin != nil {
		cmd.Stdin = command.Stdin
	}
	if command.Stdout != nil {
		cmd.Stdout = command.Stdout
	}
	if command.Stderr != nil {
		cmd.Stderr = command.Stderr
	}
	if len(cmd.Args) > 0 {
		cmd.Args[0] = cmd.Path
	}
	if err := cmd.Start(); err != nil {
		tree.Close()
		return nil, fmt.Errorf("sandbox native: %w", err)
	}
	if cmd.Process != nil {
		// 挂不上不放弃执行：派发已经发生，退化成"只杀直接子进程"比报错有用，
		// 差别由 Degraded() 说得出。
		_ = tree.Attach(cmd.Process.Pid)
	}
	return &nativeProcess{cmd: cmd, tree: tree, ctx: ctx}, nil
}

// nativeProcess 是 native provider 的执行体。
type nativeProcess struct {
	cmd  *exec.Cmd
	tree *security.ProcessTree
	ctx  context.Context
}

// Wait 等终态并合成 SandboxExit。三条路都收敛：
//   - ctx 预算耗尽 → TimedOut；
//   - ctx 其它取消（用户停止/会话销毁）→ Canceled；
//   - 命令退出 → ExitCode（ErrWaitDelay 按 os/exec 的定义视为命令已成功）。
func (p *nativeProcess) Wait() (dto.SandboxExit, error) {
	waitErr := p.cmd.Wait()
	p.tree.Close()
	exit := dto.SandboxExit{}
	if p.ctx.Err() == context.DeadlineExceeded {
		exit.TimedOut = true
		return exit, nil
	}
	if p.ctx.Err() != nil {
		exit.Canceled = true
		return exit, nil
	}
	if errors.Is(waitErr, exec.ErrWaitDelay) {
		// 进程自己已退出，只是输出管道被孙进程多握了一会儿：命令成了。
		return exit, nil
	}
	if exitErr, ok := waitErr.(*exec.ExitError); ok {
		exit.ExitCode = exitErr.ExitCode()
		return exit, nil
	}
	if waitErr != nil {
		return exit, fmt.Errorf("sandbox native: wait: %w", waitErr)
	}
	return exit, nil
}

// Stop 终止整棵树。
func (p *nativeProcess) Stop() error { return p.tree.Terminate() }

// Close 释放 Job/进程组资源（KILL_ON_JOB_CLOSE 带走漏网进程）。
func (p *nativeProcess) Close() { p.tree.Close() }

// Degraded 报告终止能力退化（Job 建不出来/进程没挂上）。
func (p *nativeProcess) Degraded() bool { return p.tree.Degraded() }
