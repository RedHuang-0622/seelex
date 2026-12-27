//go:build linux

package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// bwrap_linux.go —— bubblewrap provider（Linux，方案 plan.md 步骤 9）。
//
// 它做什么：user namespace + mount namespace 的文件/网络真实隔离——
//   - --unshare-all：pid/net/ipc/uts/cgroup 全部隔离（Network=none/allowlist 时
//     含 net；allowlist 的按域名过滤 bwrap 做不到 → strict 裁决为缺能力，不伪装）；
//   - 工具链只读挂载（/usr、/bin、/lib 等存在的目录）+ 工作区读写挂载 +
//     /proc /dev /tmp 最小重建；
//   - --clearenv 后按清洗契约重建环境；
//   - --die-with-parent：宿主死了沙箱进程跟着走。
//
// 需要内核开启非特权 user namespace（Ubuntu 23.04+ 默认开；老内核/公司策略关的
// 环境由 Probe 探测出来，不假装隔离）。

// NewBwrap 构造 bubblewrap provider（仅 linux 构建登记）。
func NewBwrap() Provider { return &bwrapProvider{} }

type bwrapProvider struct{}

func (p *bwrapProvider) Name() dto.SandboxProviderName { return dto.SandboxProviderBwrap }

// Probe 做一次**真实冒烟**：`bwrap --unshare-all --ro-bind / / true` 跑得通才算可用。
// --version 存在不代表 user namespace 能建（内核策略），所以冒烟是判据本身。
func (p *bwrapProvider) Probe(ctx context.Context, spec dto.SandboxSpec) (dto.SandboxCapabilities, error) {
	path, err := exec.LookPath("bwrap")
	if err != nil {
		return dto.SandboxCapabilities{}, fmt.Errorf("sandbox bwrap: 未找到 bubblewrap（bwrap）: %w", err)
	}
	smoke := exec.CommandContext(ctx, path, "--unshare-all", "--ro-bind", "/", "/", "--dev", "/dev", "--", "/bin/true")
	if output, smokeErr := smoke.CombinedOutput(); smokeErr != nil {
		return dto.SandboxCapabilities{}, fmt.Errorf(
			"sandbox bwrap: 冒烟失败（user namespace 可能被禁用）: %v: %s",
			smokeErr, strings.TrimSpace(string(output)))
	}
	network := spec.Network == dto.NetworkNone || spec.Network == dto.NetworkAllowlist
	return dto.SandboxCapabilities{
		Provider:    string(p.Name()),
		Isolation:   string(dto.SandboxStrict),
		Filesystem:  true,
		Network:     network,
		EnvScrubbed: true,
	}, nil
}

// Start 组装 bwrap 命令行并启动（真正跑的是 bwrap 进程，命令是它的参数尾巴）。
func (p *bwrapProvider) Start(ctx context.Context, spec dto.SandboxSpec, command dto.SandboxCommand) (Instance, error) {
	path, err := exec.LookPath("bwrap")
	if err != nil {
		return nil, fmt.Errorf("sandbox bwrap: 未找到 bubblewrap（bwrap）: %w", err)
	}
	if command.Dir == "" && spec.Workdir != "" {
		command.Dir = spec.Workdir
	}
	argv := []string{
		"--unshare-all", "--die-with-parent", "--new-session",
		"--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp",
	}
	// 工具链只读挂载：存在的目录才挂（发行版差异；--ro-bind-try 在老版本不稳定，
	// 逐一存在性判断最诚实）。
	for _, dir := range []string{"/usr", "/bin", "/sbin", "/lib", "/lib64"} {
		if _, statErr := os.Stat(dir); statErr == nil {
			argv = append(argv, "--ro-bind", dir, dir)
		}
	}
	// 系统基础只读件：bash 解析 /etc/passwd、/etc/resolv.conf 等需要。
	if _, statErr := os.Stat("/etc"); statErr == nil {
		argv = append(argv, "--ro-bind", "/etc", "/etc")
	}
	// 工作区读写挂载；ReadRoots 附加只读挂载（白名单外不给）。
	if spec.WorkspaceRoot != "" {
		argv = append(argv, "--bind", spec.WorkspaceRoot, spec.WorkspaceRoot)
	}
	for _, readRoot := range spec.ReadRoots {
		argv = append(argv, "--ro-bind", readRoot, readRoot)
	}
	// 网络：unshare-all 已含 net。Network=all 需要放开网络——bwrap 无法部分
	// unshare 后共享 net（--share-net 与 unshare-all 冲突），显式拒绝而不是
	// 静默给一个断网的"all"。
	if spec.Network == dto.NetworkAll {
		return nil, &dto.CapabilityError{
			Provider: string(dto.SandboxProviderBwrap),
			Required: string(dto.SandboxStrict),
			Missing:  []string{"network=all（需要宿主网络的命令请显式关闭 strict）"},
		}
	}
	// 环境：clearenv 后按清洗契约重建（基础变量透传 + 凭据清洗 / 显式白名单）。
	argv = append(argv, "--clearenv")
	for _, entry := range EnvironmentForAllowlist(spec.EnvAllowlist, SystemEnviron()) {
		name, value, _ := strings.Cut(entry, "=")
		argv = append(argv, "--setenv", name, value)
	}
	if command.Dir != "" {
		argv = append(argv, "--chdir", command.Dir)
	}
	argv = append(argv, "--", command.Path)
	argv = append(argv, command.Args...)

	cmd := exec.CommandContext(ctx, path, argv...)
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
	cmd.Env = EnvironmentForAllowlist(spec.EnvAllowlist, SystemEnviron()) // bwrap 自身的环境
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("sandbox bwrap: %w", err)
	}
	return &bwrapProcess{cmd: cmd, ctx: ctx}, nil
}

// bwrapProcess 是 bwrap provider 的执行体（bwrap 进程本身即进程组长——
// die-with-parent 保证宿主退出带走沙箱；Stop 杀 bwrap 进程组）。
type bwrapProcess struct {
	cmd  *exec.Cmd
	ctx  context.Context
	done bool
}

func (p *bwrapProcess) Wait() (dto.SandboxExit, error) {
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
		return exit, fmt.Errorf("sandbox bwrap: wait: %w", waitErr)
	}
	return exit, nil
}

// Stop 对 bwrap 进程组发终止（bwrap 自己会带走 namespace 里的一切）。
func (p *bwrapProcess) Stop() error {
	if p.cmd.Process == nil {
		return fmt.Errorf("sandbox bwrap: 执行体未启动")
	}
	return p.cmd.Process.Kill()
}

// Close 无独立系统资源（namespace 随进程消失）。
func (p *bwrapProcess) Close() {}

// Degraded 恒 false：bwrap 的终止面就是进程本身，没有"挂不上"形态。
func (p *bwrapProcess) Degraded() bool { return false }
