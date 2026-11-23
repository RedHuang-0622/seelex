//go:build windows

package sandbox

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	security "github.com/RedHuang-0622/seelex/backend/limit/gate"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// restricted_windows.go —— Windows 受限令牌 provider（v1，方案 plan.md 步骤 5）。
//
// 它做什么（同用户降权执行域）：
//   - CreateRestrictedToken + DISABLE_MAX_PRIVILEGE：剥离全部管理员特权
//     （SeDebug/SeBackup/SeLoadDriver…只留 SeChangeNotify 供目录遍历）——子进程
//     无法经特权绕过 ACL；
//   - Job Object（复用 security.ProcessTree）：整棵进程树可终止 + KILL_ON_JOB_CLOSE；
//   - 凭据环境清洗（与 native 同一份判据）。
//
// 它不做什么（如实上报，绝不虚报）：
//   - 文件边界：受限令牌**没有**加 restricted SID（加了就必须给工具链路径全部
//     补 ACL，那要改写系统目录权限——不做这种侵入式变更），文件访问与父进程同宽；
//   - 网络边界：v1 不含 WFP 过滤。
//
// 因此 Probe 报告 Filesystem=false / Network=false / PrivilegesStripped=true；
// strict 档在这台机器上由 Manager 裁决为 fail closed（这是显式缺口，等待
// v2 AppContainer / WFP），cwd_gate 档可用它替代 native 获得特权剥离加固。
//
// 启动前提：CreateProcessAsUser 需要 SeAssignPrimaryTokenPrivilege +
// SeIncreaseQuotaPrivilege（提权进程/服务才有）。Probe 尝试启用这两个特权，
// 启用不了 = provider 不可用（不是降级，是没这个能力）。

// NewRestricted 构造 Windows 受限令牌 provider（仅 windows 构建登记）。
func NewRestricted() Provider { return &restrictedProvider{} }

// CreateRestrictedToken 是 advapi32 的惰性绑定（x/sys 未提供该 API）。
// 参数：ExistingToken, Flags, 0 限制 SID, 删除特权数, 删除特权表,
// 0 删除组, 0, 1 受限 SID, 受限表, NewToken。
var (
	modadvapi32               = windows.NewLazySystemDLL("advapi32.dll")
	procCreateRestrictedToken = modadvapi32.NewProc("CreateRestrictedToken")
)

// DISABLE_MAX_PRIVILEGE（0x1）：新令牌删除除 SeChangeNotifyPrivilege 之外的全部特权。
const tokenDisableMaxPrivilege = 0x1

// 本次执行需要的特权名（写入侧注释：CreateProcessAsUser 的调用前提）。
const (
	seAssignPrimaryTokenPrivilege = "SeAssignPrimaryTokenPrivilege"
	seIncreaseQuotaPrivilege      = "SeIncreaseQuotaPrivilege"
)

type restrictedProvider struct{}

// Name 是 provider 的稳定名。
func (p *restrictedProvider) Name() dto.SandboxProviderName {
	return dto.SandboxProviderWindowsRestricted
}

// Probe 尝试启用 CreateProcessAsUser 所需特权；成功 = 可用（特权剥离 + Job）。
func (p *restrictedProvider) Probe(_ context.Context, _ dto.SandboxSpec) (dto.SandboxCapabilities, error) {
	for _, name := range []string{seAssignPrimaryTokenPrivilege, seIncreaseQuotaPrivilege} {
		if err := enableTokenPrivilege(name); err != nil {
			return dto.SandboxCapabilities{}, fmt.Errorf(
				"sandbox restricted: 特权 %s 不可用（受限令牌启动需要提权进程/服务；%v）", name, err)
		}
	}
	return dto.SandboxCapabilities{
		Provider:           string(p.Name()),
		Isolation:          string(dto.SandboxCWDGate),
		EnvScrubbed:        true,
		PrivilegesStripped: true,
		Degraded:           true,
		Reason:             "windows_restricted v1：特权剥离 + Job Object + 凭据清洗；文件/网络边界未实施（v2 AppContainer/WFP）",
	}, nil
}

// Start 以受限令牌启动命令（CREATE_SUSPENDED → 挂 Job → Resume）。
func (p *restrictedProvider) Start(ctx context.Context, spec dto.SandboxSpec, command dto.SandboxCommand) (Instance, error) {
	if command.Dir == "" && spec.Workdir != "" {
		command.Dir = spec.Workdir
	}
	// 自我探针：特权启不了就不起进程（Probe 与 Start 之间特权可能被回收）。
	for _, name := range []string{seAssignPrimaryTokenPrivilege, seIncreaseQuotaPrivilege} {
		if err := enableTokenPrivilege(name); err != nil {
			return nil, fmt.Errorf("sandbox restricted: 启动前特权检查失败（%s）: %w", name, err)
		}
	}
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(),
		windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY, &token); err != nil {
		return nil, fmt.Errorf("sandbox restricted: OpenProcessToken: %w", err)
	}
	defer token.Close()

	var restricted windows.Token
	ret, _, callErr := procCreateRestrictedToken.Call(
		uintptr(token),
		uintptr(tokenDisableMaxPrivilege),
		0, 0, 0, // 0 限制 SID / 0 删除组
		0, 0, // 0 删除特权（DISABLE_MAX_PRIVILEGE 全包）
		0, 0, // 0 受限 SID（v1 不加 restricted SID——见文件头注）
		uintptr(unsafe.Pointer(&restricted)),
	)
	if ret == 0 {
		return nil, fmt.Errorf("sandbox restricted: CreateRestrictedToken: %w", callErr)
	}
	defer restricted.Close()

	envBlock, err := environmentBlock(EnvironmentForAllowlist(spec.EnvAllowlist, SystemEnviron()))
	if err != nil {
		return nil, err
	}
	defer windows.DestroyEnvironmentBlock(envBlock)

	appName, err := windows.UTF16PtrFromString(command.Path)
	if err != nil {
		return nil, fmt.Errorf("sandbox restricted: 应用路径: %w", err)
	}
	cmdLine, err := windows.UTF16PtrFromString(quoteWindowsCommandLine(command.Path, command.Args))
	if err != nil {
		return nil, fmt.Errorf("sandbox restricted: 命令行: %w", err)
	}
	var dirPtr *uint16
	if command.Dir != "" {
		dirPtr, err = windows.UTF16PtrFromString(command.Dir)
		if err != nil {
			return nil, fmt.Errorf("sandbox restricted: 工作目录: %w", err)
		}
	}

	// stdin/stdout/stderr 句柄继承：同用户令牌（受限令牌是本令牌的派生），
	// 内核级句柄复制不经过令牌授权检查，照常工作。
	stdinHandle, stdoutHandle, stderrHandle, closeHandles, err := stdHandles(command)
	if err != nil {
		return nil, err
	}
	defer closeHandles()

	siEx := &windows.StartupInfo{
		Flags:     windows.STARTF_USESTDHANDLES,
		StdInput:  stdinHandle,
		StdOutput: stdoutHandle,
		StdErr:    stderrHandle,
	}
	// CREATE_SUSPENDED：先挂 Job 再跑，杜绝"起跑到挂 Job 之间"的漏网窗口；
	// CREATE_NEW_PROCESS_GROUP：与 exec 链同口径（控制台信号不打进来）。
	creationFlags := uint32(windows.CREATE_SUSPENDED) | uint32(windows.CREATE_NEW_PROCESS_GROUP) |
		uint32(windows.CREATE_UNICODE_ENVIRONMENT)
	var pi windows.ProcessInformation
	if err := windows.CreateProcessAsUser(restricted, appName, cmdLine,
		nil, nil, true, creationFlags, envBlock, dirPtr, siEx, &pi); err != nil {
		return nil, fmt.Errorf("sandbox restricted: CreateProcessAsUser: %w", err)
	}
	defer windows.CloseHandle(pi.Thread)

	tree := security.NewProcessTree()
	proc := &restrictedProcess{
		handle: pi.Process,
		pid:    int(pi.ProcessId),
		tree:   tree,
		ctx:    ctx,
	}
	if err := tree.Attach(int(pi.ProcessId)); err != nil && !tree.Degraded() {
		// Attach 失败但树还在：退化路径由 Degraded 说清，不放弃执行。
		_ = err
	}
	if _, err := windows.ResumeThread(pi.Thread); err != nil {
		_ = proc.Stop()
		proc.Close()
		return nil, fmt.Errorf("sandbox restricted: ResumeThread: %w", err)
	}
	return proc, nil
}

// restrictedProcess 是 restricted provider 的执行体（Wait/Stop/Close 全部落在
// 进程句柄 + Job 上，不依赖 os/exec）。
type restrictedProcess struct {
	handle    windows.Handle
	pid       int
	tree      *security.ProcessTree
	ctx       context.Context
	waitOnce  bool
	closeOnce bool
	mu        sync.Mutex
}

// Wait 等进程终态（ctx 取消先走 Stop，由 manager/caller 语义决定；这里只等句柄）。
func (p *restrictedProcess) Wait() (dto.SandboxExit, error) {
	p.mu.Lock()
	p.waitOnce = true
	p.mu.Unlock()
	event, err := windows.WaitForSingleObject(p.handle, windows.INFINITE)
	if err != nil && event != windows.WAIT_OBJECT_0 {
		return dto.SandboxExit{}, fmt.Errorf("sandbox restricted: wait: %w", err)
	}
	var code uint32
	if err := windows.GetExitCodeProcess(p.handle, &code); err != nil {
		return dto.SandboxExit{}, fmt.Errorf("sandbox restricted: exit code: %w", err)
	}
	exit := dto.SandboxExit{ExitCode: int(code)}
	p.tree.Close()
	if p.ctx.Err() == context.DeadlineExceeded {
		exit.TimedOut = true
	}
	if p.ctx.Err() != nil && p.ctx.Err() != context.DeadlineExceeded {
		exit.Canceled = true
	}
	return exit, nil
}

// Stop 终止整棵树（Job 覆盖受限令牌进程及其子进程）。
func (p *restrictedProcess) Stop() error { return p.tree.Terminate() }

// Close 释放 Job 与进程句柄。
func (p *restrictedProcess) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closeOnce {
		return
	}
	p.closeOnce = true
	p.tree.Close()
	_ = windows.CloseHandle(p.handle)
}

// Degraded 报告终止能力退化。
func (p *restrictedProcess) Degraded() bool { return p.tree.Degraded() }

// enableTokenPrivilege 在**当前进程令牌**上启用一个特权（存在但禁用 → 启用；
// 不存在 → 错误 = provider 不可用的根据）。
func enableTokenPrivilege(name string) error {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(),
		windows.TOKEN_QUERY|windows.TOKEN_ADJUST_PRIVILEGES, &token); err != nil {
		return err
	}
	defer token.Close()
	lookupValue, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	var luid windows.LUID
	if err := windows.LookupPrivilegeValue(nil, lookupValue, &luid); err != nil {
		return err
	}
	tp := windows.Tokenprivileges{
		PrivilegeCount: 1,
		Privileges: [1]windows.LUIDAndAttributes{
			{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED},
		},
	}
	// AdjustTokenPrivileges 对"已启用"返回 ERROR_NOT_ALL_ASSIGNED 之外的形态：
	// 以 GetLastError 的 ERROR_NOT_ALL_ASSIGNED 判失败，其余（含 0）算成功。
	if err := windows.AdjustTokenPrivileges(token, false, &tp, 0, nil, nil); err != nil {
		if !strings.Contains(err.Error(), "not all privileges") {
			return err
		}
		return fmt.Errorf("特权 %s 未被授予", name)
	}
	return nil
}

// environmentBlock 把清洗后的 environ 装成 Windows 双零结尾的环境块
// （CreateProcessAsUser 的 env 参数形状）。
func environmentBlock(environ []string) (*uint16, error) {
	if len(environ) == 0 {
		return nil, fmt.Errorf("sandbox restricted: 环境块为空（拒绝在无 PATH/SystemRoot 的环境里启动）")
	}
	var builder strings.Builder
	for _, entry := range environ {
		builder.WriteString(entry)
		builder.WriteByte(0)
	}
	builder.WriteByte(0)
	block, err := windows.UTF16FromString(builder.String())
	if err != nil {
		return nil, fmt.Errorf("sandbox restricted: 环境块编码: %w", err)
	}
	return &block[0], nil
}

// stdHandles 把 SandboxCommand 的 io 通道落成可继承的系统句柄。v1 只接受
// *os.File（后台作业的日志文件、同步链后续接管道）；其它 writer 显式拒绝——
// bytes.Buffer 的同步面由 native provider 承担，restricted 不做静默桥接。
func stdHandles(command dto.SandboxCommand) (stdin, stdout, stderr windows.Handle, closeFn func(), err error) {
	closeFn = func() {}
	if command.Stdin != nil {
		file, ok := command.Stdin.(*os.File)
		if !ok {
			return 0, 0, 0, closeFn, errUnsupportedStdio
		}
		stdin = windows.Handle(file.Fd())
	}
	if command.Stdout != nil {
		file, ok := command.Stdout.(*os.File)
		if !ok {
			return 0, 0, 0, closeFn, errUnsupportedStdio
		}
		stdout = windows.Handle(file.Fd())
	}
	if command.Stderr != nil {
		file, ok := command.Stderr.(*os.File)
		if !ok {
			return 0, 0, 0, closeFn, errUnsupportedStdio
		}
		stderr = windows.Handle(file.Fd())
	}
	return stdin, stdout, stderr, closeFn, nil
}

// errUnsupportedStdio 是 stdio 形态的显式拒绝（不静默桥接、不静默丢输出）。
var errUnsupportedStdio = fmt.Errorf("sandbox restricted: v1 仅支持 *os.File 形态的 stdio（同步缓冲面走 native provider）")

// quoteWindowsCommandLine 按 Windows 引用规则拼命令行（syscall.EscapeArg 语义）。
func quoteWindowsCommandLine(path string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, syscall.EscapeArg(path))
	for _, arg := range args {
		parts = append(parts, syscall.EscapeArg(arg))
	}
	return strings.Join(parts, " ")
}
