//go:build windows

package sandbox

import (
	"context"
	crand "crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"

	security "github.com/RedHuang-0622/seelex/backend/limit/gate"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// appcontainer_windows.go —— Windows v2 AppContainer provider（方案 plan.md
// "Windows 落地顺序 v2"：package identity 档）。
//
// 它做什么（**真实 OS 级隔离**，与 v1 restricted 的本质区别）：
//   - 子进程运行在 AppContainer 令牌下：除非 ACL 显式授予 AppContainer SID，
//     文件/注册表访问一律被拒——系统目录（Program Files、System32）自带
//     "ALL APPLICATION PACKAGES"(S-1-15-2-1) 的读+执行 ACE，工具链可用；
//     工作区根由启动前**追加 ACE** 授予（只动工作区，收尾恢复原 DACL）；
//   - 未授予 internet capability SID ⇒ **网络全部阻断**（含回环）；
//   - AppContainer 令牌无管理特权 ⇒ 特权剥离天然成立；
//   - Job Object（复用 security.ProcessTree）整树可终止。
//
// 启动链（每条命令一次性资源，Close 全部回收）：
//	CreateAppContainerProfile（userenv）→ 工作区追加 ACE（GetNamedSecurityInfo →
//	SDDL 插入 ACE → SetNamedSecurityInfo）→ InitializeProcThreadAttributeList +
//	SECURITY_CAPABILITIES 属性 → CreateProcessW(CREATE_SUSPENDED |
//	EXTENDED_STARTUPINFO_PRESENT) → 挂 Job → ResumeThread。
//
// 失败语义：链条上任何一步失败 = provider 不可用（Probe 如实全链冒烟，Start
// 拒绝启动），绝不退化成普通进程。stdio 只接 *os.File（与 restricted 同纪律）。
//
// 生命周期关键点（Review 必查）：SECURITY_CAPABILITIES 结构体被属性链**按指针**
// 持有，MSDN 要求它存活到 CreateProcess 之后、属性链删除之前——因此 caps 指针
// 钉在执行体结构体里，Close 时随属性链一起释放，绝不放局部变量。

// NewAppContainer 构造 Windows AppContainer provider（仅 windows 构建登记）。
func NewAppContainer() Provider { return &appContainerProvider{} }

type appContainerProvider struct{}

// Name 是 provider 的稳定名。
func (p *appContainerProvider) Name() dto.SandboxProviderName {
	return dto.SandboxProviderWindowsAppContainer
}

// Win32 惰性绑定（属性链侧；kernel32）。
var (
	modkernel32acl                   = windows.NewLazySystemDLL("kernel32.dll")
	procInitializeProcThreadAttrList = modkernel32acl.NewProc("InitializeProcThreadAttributeList")
	procUpdateProcThreadAttribute    = modkernel32acl.NewProc("UpdateProcThreadAttribute")
	procDeleteProcThreadAttrList     = modkernel32acl.NewProc("DeleteProcThreadAttributeList")
)

// Win32 常量（属性链侧；SDK 同值）。
const (
	procThreadAttributeSecurityCaps = 0x0002000E // PROC_THREAD_ATTRIBUTE_SECURITY_CAPABILITIES
	extendedStartupInfoPresent      = 0x00080000
	attrListCapabilityCount         = 1
)

// securityCapabilities 的内存布局与 win32 SDK SECURITY_CAPABILITIES 一致。
type securityCapabilities struct {
	appContainerSID *windows.SID
	capabilities    uintptr // SID_AND_ATTRIBUTES 数组（v1 无 capability）
	capabilityCount uint32
}

// Probe 做**全链冒烟**：在临时目录上走一遍 profile→ACE→启动→等待→回收。
// 成功 = AppContainer 启动链在本机可用；任何一步失败都如实报告不可用。
func (p *appContainerProvider) Probe(ctx context.Context, _ dto.SandboxSpec) (dto.SandboxCapabilities, error) {
	probeRoot := probeRootFactory()
	defer os.RemoveAll(probeRoot)
	instance, err := p.startInstance(ctx, probeRoot, probeRoot, dto.SandboxSpec{},
		dto.SandboxCommand{Path: "cmd.exe", Args: []string{"/d", "/s", "/c", "exit 0"}},
		"seelex-probe")
	if err != nil {
		return dto.SandboxCapabilities{}, fmt.Errorf("sandbox appcontainer: 冒烟失败: %w", err)
	}
	exit, waitErr := instance.Wait()
	instance.Close()
	if waitErr != nil {
		return dto.SandboxCapabilities{}, fmt.Errorf("sandbox appcontainer: 冒烟等待失败: %w", waitErr)
	}
	if exit.ExitCode != 0 || exit.TimedOut || exit.Canceled {
		return dto.SandboxCapabilities{}, fmt.Errorf(
			"sandbox appcontainer: 冒烟命令未正常退出（exit=%d timeout=%v canceled=%v）",
			exit.ExitCode, exit.TimedOut, exit.Canceled)
	}
	return dto.SandboxCapabilities{
		Provider:           string(p.Name()),
		Isolation:          string(dto.SandboxStrict),
		Filesystem:         true,
		Network:            true,
		EnvScrubbed:        true,
		PrivilegesStripped: true,
	}, nil
}

// probeRootFactory 是探测临时工作区的工厂（测试注入缝：真实创建临时目录）。
var probeRootFactory = func() string {
	dir, err := os.MkdirTemp("", "seelex-ac-probe-")
	if err != nil {
		return ""
	}
	return dir
}

// Start 组装 AppContainer 执行体。spec.WorkspaceRoot 必须非空（ACE 授予面）。
func (p *appContainerProvider) Start(ctx context.Context, spec dto.SandboxSpec, command dto.SandboxCommand) (Instance, error) {
	root := spec.WorkspaceRoot
	if root == "" {
		return nil, fmt.Errorf("sandbox appcontainer: WorkspaceRoot 为空（ACE 授予面缺失）")
	}
	workdir := spec.Workdir
	if workdir == "" {
		workdir = root
	}
	return p.startInstance(ctx, root, workdir, spec, command, "")
}

// startInstance 是 Probe 与 Start 共用的装配体；containerName 空时按随机名生成
// （probe 用固定名便于诊断）。
func (p *appContainerProvider) startInstance(ctx context.Context, root, workdir string, spec dto.SandboxSpec, command dto.SandboxCommand, containerName string) (Instance, error) {
	if containerName == "" {
		containerName = "seelex-sbx-" + randomHex(8)
	}
	if command.Dir == "" {
		command.Dir = workdir
	}

	// 1. AppContainer profile（用户级；Close 时删除）。
	sid, err := createAppContainerProfile(containerName)
	if err != nil {
		return nil, err
	}

	// 2. 工作区追加 ACE（记录原 SDDL 供收尾恢复）。
	prevSDDL, err := grantWorkspaceACE(root, sid)
	if err != nil {
		deleteAppContainerProfile(containerName)
		return nil, err
	}

	// 3. stdio 句柄（只接 *os.File）。
	stdinHandle, stdoutHandle, stderrHandle, err := fileStdHandles(command)
	if err != nil {
		revertWorkspaceACE(root, prevSDDL)
		deleteAppContainerProfile(containerName)
		return nil, err
	}

	// 4. 进程属性链：SECURITY_CAPABILITIES（caps 指针必须存活到 Close）。
	attrList, caps, err := newSecurityCapabilitiesAttribute(sid)
	if err != nil {
		revertWorkspaceACE(root, prevSDDL)
		deleteAppContainerProfile(containerName)
		return nil, err
	}

	// 5. 环境：清洗 + TMP/TEMP/HOME 指到工作区（AppContainer 对用户目录无访问）。
	env := EnvironmentForAllowlist(spec.EnvAllowlist, SystemEnviron())
	env = append(env, workspaceEnvOverrides(root)...)

	appName, appErr := windows.UTF16PtrFromString(command.Path)
	cmdLine, cmdErr := windows.UTF16PtrFromString(quoteWindowsCommandLine(command.Path, command.Args))
	var dirPtr *uint16
	var dirErr error
	if command.Dir != "" {
		dirPtr, dirErr = windows.UTF16PtrFromString(command.Dir)
	}
	if appErr != nil || cmdErr != nil || dirErr != nil {
		freeACResources(attrList, root, prevSDDL, containerName)
		return nil, fmt.Errorf("sandbox appcontainer: 路径编码失败: %v/%v/%v", appErr, cmdErr, dirErr)
	}
	envBlock, envErr := environmentBlock(env)
	if envErr != nil {
		freeACResources(attrList, root, prevSDDL, containerName)
		return nil, envErr
	}

	siex := startupInfoExW{}
	siex.startupInfo.Cb = uint32(unsafe.Sizeof(siex))
	siex.startupInfo.Flags = windows.STARTF_USESTDHANDLES
	siex.startupInfo.StdInput = stdinHandle
	siex.startupInfo.StdOutput = stdoutHandle
	siex.startupInfo.StdErr = stderrHandle
	siex.attributeList = attrList

	creationFlags := uint32(windows.CREATE_SUSPENDED) | uint32(windows.CREATE_NEW_PROCESS_GROUP) |
		uint32(windows.CREATE_UNICODE_ENVIRONMENT) | uint32(extendedStartupInfoPresent)
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(appName, cmdLine, nil, nil, true, creationFlags, envBlock, dirPtr,
		&siex.startupInfo, &pi); err != nil {
		freeACResources(attrList, root, prevSDDL, containerName)
		return nil, fmt.Errorf("sandbox appcontainer: CreateProcess: %w", err)
	}
	defer windows.CloseHandle(pi.Thread)

	tree := security.NewProcessTree()
	if attachErr := tree.Attach(int(pi.ProcessId)); attachErr != nil && !tree.Degraded() {
		// 挂 Job 失败不放弃执行：退化由 Degraded 说清（终止只及直接子进程）。
		_ = attachErr
	}
	if _, err := windows.ResumeThread(pi.Thread); err != nil {
		_ = tree.Terminate()
		tree.Close()
		windows.CloseHandle(pi.Process)
		freeACResources(attrList, root, prevSDDL, containerName)
		return nil, fmt.Errorf("sandbox appcontainer: ResumeThread: %w", err)
	}

	return &appContainerProcess{
		handle:        pi.Process,
		pid:           int(pi.ProcessId),
		tree:          tree,
		ctx:           ctx,
		attrs:         attrList,
		caps:          caps,
		containerName: containerName,
		workspaceRoot: root,
		prevSDDL:      prevSDDL,
	}, nil
}

// startupInfoExW 与 win32 SDK STARTUPINFOEXW 一致（属性链指针跟在 StartupInfo 后）。
type startupInfoExW struct {
	startupInfo   windows.StartupInfo
	attributeList unsafe.Pointer
}

// appContainerProcess 是 AppContainer provider 的执行体。
type appContainerProcess struct {
	handle windows.Handle
	pid    int
	tree   *security.ProcessTree
	ctx    context.Context
	attrs  unsafe.Pointer
	// caps 被属性链按指针持有（见文件头注生命周期关键点），钉在执行体上防 GC。
	caps          *securityCapabilities
	containerName string
	workspaceRoot string
	prevSDDL      string
	closeOnce     sync.Once
}

// Wait 等终态并合成 SandboxExit（ctx 超时/取消旗标与 restricted 同口径）。
func (p *appContainerProcess) Wait() (dto.SandboxExit, error) {
	event, err := windows.WaitForSingleObject(p.handle, windows.INFINITE)
	if err != nil && event != windows.WAIT_OBJECT_0 {
		return dto.SandboxExit{}, fmt.Errorf("sandbox appcontainer: wait: %w", err)
	}
	var code uint32
	if err := windows.GetExitCodeProcess(p.handle, &code); err != nil {
		return dto.SandboxExit{}, fmt.Errorf("sandbox appcontainer: exit code: %w", err)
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

// Stop 终止整棵树（Job 覆盖 AppContainer 子进程及其子树）。
func (p *appContainerProcess) Stop() error { return p.tree.Terminate() }

// Close 释放全部一次性资源：Job（KILL_ON_JOB_CLOSE 带走漏网进程）、进程句柄、
// 属性链、工作区 DACL 恢复、AppContainer profile 删除。幂等（closeOnce）。
func (p *appContainerProcess) Close() {
	p.closeOnce.Do(func() {
		p.tree.Close()
		_ = windows.CloseHandle(p.handle)
		deleteSecurityAttributeList(p.attrs)
		revertWorkspaceACE(p.workspaceRoot, p.prevSDDL)
		deleteAppContainerProfile(p.containerName)
	})
}

// Degraded 报告终止能力退化。
func (p *appContainerProcess) Degraded() bool { return p.tree.Degraded() }

// ── Win32 组装助手 ──────────────────────────────────────────────────────

// newSecurityCapabilitiesAttribute 构造含 SECURITY_CAPABILITIES 的进程属性链。
// 返回 attrList 与 **caps 指针**——MSDN：UpdateProcThreadAttribute 只存指针，
// 值必须存活到 CreateProcess 之后、属性链删除之前；caps 由执行体钉住（见文件头注）。
func newSecurityCapabilitiesAttribute(sid *windows.SID) (unsafe.Pointer, *securityCapabilities, error) {
	var size uintptr
	procInitializeProcThreadAttrList.Call(0, uintptr(attrListCapabilityCount), 0, uintptr(unsafe.Pointer(&size)))
	if size == 0 {
		return nil, nil, fmt.Errorf("sandbox appcontainer: 属性链尺寸查询失败")
	}
	buffer := make([]byte, size)
	attrList := unsafe.Pointer(&buffer[0])
	if ok, _, callErr := procInitializeProcThreadAttrList.Call(
		uintptr(attrList), uintptr(attrListCapabilityCount), 0, uintptr(unsafe.Pointer(&size)),
	); ok == 0 {
		return nil, nil, fmt.Errorf("sandbox appcontainer: InitializeProcThreadAttributeList: %v", callErr)
	}
	caps := &securityCapabilities{appContainerSID: sid}
	if ok, _, callErr := procUpdateProcThreadAttribute.Call(
		uintptr(attrList),
		0,
		uintptr(procThreadAttributeSecurityCaps),
		uintptr(unsafe.Pointer(caps)),
		unsafe.Sizeof(*caps),
		0, 0,
	); ok == 0 {
		deleteSecurityAttributeList(attrList)
		return nil, nil, fmt.Errorf("sandbox appcontainer: UpdateProcThreadAttribute: %v", callErr)
	}
	return attrList, caps, nil
}

// deleteSecurityAttributeList 释放属性链（Close/错误路径都要调）。
func deleteSecurityAttributeList(attrList unsafe.Pointer) {
	if attrList == nil {
		return
	}
	procDeleteProcThreadAttrList.Call(uintptr(attrList))
}

// freeACResources 是 Start 错误路径的统一回收（属性链 + DACL 恢复 + profile 删除）。
func freeACResources(attrList unsafe.Pointer, root, prevSDDL, containerName string) {
	deleteSecurityAttributeList(attrList)
	revertWorkspaceACE(root, prevSDDL)
	deleteAppContainerProfile(containerName)
}

// fileStdHandles 是 AppContainer 版的 stdio 句柄装配（与 restricted 同纪律：
// 只接 *os.File，nil = 不设该通道，其余 writer 显式拒绝）。
func fileStdHandles(command dto.SandboxCommand) (stdin, stdout, stderr windows.Handle, err error) {
	toHandle := func(channel any) (windows.Handle, error) {
		if channel == nil {
			return 0, nil
		}
		file, ok := channel.(*os.File)
		if !ok {
			return 0, errUnsupportedStdio
		}
		return windows.Handle(file.Fd()), nil
	}
	if stdin, err = toHandle(command.Stdin); err != nil {
		return 0, 0, 0, err
	}
	if stdout, err = toHandle(command.Stdout); err != nil {
		return 0, 0, 0, err
	}
	if stderr, err = toHandle(command.Stderr); err != nil {
		return 0, 0, 0, err
	}
	return stdin, stdout, stderr, nil
}

// workspaceEnvOverrides 把工具链需要的可写目录指进工作区（AppContainer 对用户
// 目录无访问；TEMP/HOME 不改，msys/git 的第一笔临时写就会被拒）。
func workspaceEnvOverrides(root string) []string {
	tmp := filepath.Join(root, ".seelex-tmp")
	_ = os.MkdirAll(tmp, 0o755)
	return []string{
		"TMP=" + tmp,
		"TEMP=" + tmp,
		"HOME=" + root,
	}
}

// randomHex 是容器名后缀的随机段（每次执行独立 profile，收尾即删）。
func randomHex(length int) string {
	buf := make([]byte, (length+1)/2)
	if _, err := crand.Read(buf); err != nil {
		return "00000000"
	}
	return hex.EncodeToString(buf)[:length]
}
