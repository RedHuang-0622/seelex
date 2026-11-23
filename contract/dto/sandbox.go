package dto

import (
	"io"
	"strings"
)

// sandbox.go 是「工具执行沙箱」的跨层词汇与契约形状（方案事实源
// docs/2026-11-20-tool-sandbox-permission/plan.md）。
//
// 生态位：权限系统回答"这次操作要不要问人、让不让做"（backend/limit/policy +
// backend/tool/registry 的 PermissionGate）；沙箱系统回答"即使已经允许做，也只能
// 碰到哪些文件、网络和资源"。本文件只放两层共用的**字面量与 DTO**——
// 不含 OS 行为（不 import os/exec、不做平台判断），平台 launcher 实现属于
// backend/limit/sandbox 域包，工具域（backend/tool/registry）通过自己声明的
// SandboxRunner 端口消费它。
//
// 两条不变式（plan.md 聚合不变式）：
//  1. full 档只表示免人工审批，不表示跳出沙箱；
//  2. 请求 strict 但平台无法提供时**直接失败**（fail closed），不得静默退化成
//     普通 exec.Command。

// SandboxMode 是沙箱强制档位（seele.yaml limits.sandbox.mode）。
//
//	off       不做任何进程隔离（仅保留路径门禁 + 环境清洗；显式关闭用）
//	cwd_gate  项目 cwd 门禁（历史默认）：命令在项目根下启动，但**不是 OS 级隔离**，
//	          进程仍可读写越界文件、访问网络。诚实口径：这是"项目作用域"，不是沙箱。
//	strict    要求 provider 实施 SandboxSpec 声明的文件/网络/资源边界；探测失败或
//	          能力缺失时任何进程都不得启动（fail closed）。
//
// 迁移期 zero value = cwd_gate（保持历史行为不变），出厂 config/seelex.yaml 显式
// 声明同一档；strict 是目标默认，只能显式开启。
type SandboxMode string

const (
	SandboxOff     SandboxMode = "off"
	SandboxCWDGate SandboxMode = "cwd_gate"
	SandboxStrict  SandboxMode = "strict"
)

// SandboxModeFor 归一配置值：空/未配置 = cwd_gate（迁移期默认，行为不变）；
// 未知取值报错（fail closed：沙箱档位的拼写错误不允许被当成"没配"）。
func SandboxModeFor(value string) (SandboxMode, error) {
	normalized := SandboxMode(strings.ToLower(strings.TrimSpace(value)))
	switch normalized {
	case "":
		return SandboxCWDGate, nil
	case SandboxOff, SandboxCWDGate, SandboxStrict:
		return normalized, nil
	default:
		return "", &SandboxConfigError{Field: "mode", Value: value,
			Reason: "未知沙箱档位（取值 off | cwd_gate | strict）"}
	}
}

// SandboxProviderName 是 provider 选择词表（limits.sandbox.provider）。
//
//	auto      按平台与能力探测自动选（目标形态）；
//	native    cwd_gate 策略（进程树 + 环境清洗 + cwd 门禁，无 OS 隔离）；
//	windows_restricted  Windows 受限令牌 provider（权限剥离 + Job Object）；
//	bwrap     Linux bubblewrap；
//	seatbelt  macOS Seatbelt（sandbox-exec profile）。
//
// 回滚 = 切回 provider/mode 配置，不是让工具 handler 恢复各自拼 exec.Command。
type SandboxProviderName string

const (
	SandboxProviderAuto                SandboxProviderName = "auto"
	SandboxProviderNative              SandboxProviderName = "native"
	SandboxProviderWindowsRestricted   SandboxProviderName = "windows_restricted"
	SandboxProviderWindowsAppContainer SandboxProviderName = "windows_appcontainer"
	SandboxProviderBwrap               SandboxProviderName = "bwrap"
	SandboxProviderSeatbelt            SandboxProviderName = "seatbelt"
)

// SandboxProviderFor 归一 provider 配置值（空 = auto）。
func SandboxProviderFor(value string) (SandboxProviderName, error) {
	normalized := SandboxProviderName(strings.ToLower(strings.TrimSpace(value)))
	switch normalized {
	case "":
		return SandboxProviderAuto, nil
	case SandboxProviderAuto, SandboxProviderNative, SandboxProviderWindowsRestricted,
		SandboxProviderWindowsAppContainer, SandboxProviderBwrap, SandboxProviderSeatbelt:
		return normalized, nil
	default:
		return "", &SandboxConfigError{Field: "provider", Value: value,
			Reason: "未知沙箱 provider（取值 auto | native | windows_restricted | windows_appcontainer | bwrap | seatbelt）"}
	}
}

// NetworkPolicy 是一次沙箱执行的网络边界声明。
//
//	none       完全断网（strict 档的默认目标）；
//	allowlist  仅允许列出的 domain/IP/port；
//	all        不限制（cwd_gate 档的现状）。
type NetworkPolicy string

const (
	NetworkNone      NetworkPolicy = "none"
	NetworkAllowlist NetworkPolicy = "allowlist"
	NetworkAll       NetworkPolicy = "all"
)

// ResourceLimits 是一次沙箱执行的资源边界声明。零值字段 = 不限制（provider 按自己
// 能实施的上限兜底，并如实上报）。
type ResourceLimits struct {
	// MemoryBytes 子进程内存上限（字节；0 = 不限制）。
	MemoryBytes int64 `json:"memory_bytes,omitempty"`
	// CPUSeconds CPU 时间上限（秒；0 = 不限制）。
	CPUSeconds int `json:"cpu_seconds,omitempty"`
	// MaxPIDs 子进程可创建的进程数上限（0 = 不限制）。
	MaxPIDs int `json:"max_pids,omitempty"`
	// TimeoutSec 整体执行超时（秒；0 = 由调用方的 ctx 预算决定）。
	TimeoutSec int `json:"timeout_sec,omitempty"`
}

// SandboxSpec 是"这次执行最多能碰什么"的完整声明：由同一次工具调用从策略解析
// 派生（权限决定回答"敢不敢让它做"，本结构回答"它最多能碰什么"），交给 provider
// 探测与实施。它是跨层 DTO：provider、网关、审计与 UI 摘要都读它。
type SandboxSpec struct {
	// SessionID / ProjectID 是归属键（审计与按会话回收用）。
	SessionID string `json:"session_id,omitempty"`
	ProjectID string `json:"project_id,omitempty"`
	// WorkspaceRoot 是本次执行的作用根（项目根或 worktree 根）；Workdir 是命令
	// 启动目录（必须落在 WorkspaceRoot 内，越界由调用方路径门拒绝）。
	WorkspaceRoot string   `json:"workspace_root"`
	Workdir       string   `json:"workdir,omitempty"`
	ReadRoots     []string `json:"read_roots,omitempty"`
	WriteRoots    []string `json:"write_roots,omitempty"`
	// DenyPaths 是显式排除的子路径（如 .seelex 会话目录与凭据配置）。
	DenyPaths []string `json:"deny_paths,omitempty"`
	// Network 是网络边界；AllowNetwork 在 Network=allowlist 时生效。
	Network      NetworkPolicy `json:"network,omitempty"`
	AllowNetwork []string      `json:"allow_network,omitempty"`
	// EnvAllowlist 是环境变量白名单（nil = 沿用"基础变量透传 + 凭据清洗"契约，
	// 见 backend/limit/sandbox 的 ScrubEnvironment；非 nil = 只透传列出的变量）。
	EnvAllowlist []string `json:"env_allowlist,omitempty"`
	// Resources 是资源边界。
	Resources ResourceLimits `json:"resources,omitempty"`
	// WorkspaceRevision 是工作区绑定版本号（M-C 审计锚：BindFor/切项目自增）。
	// 它刻意**不参与 PolicyHash**——审批卡在权限中间件生成（拿不到 ProjectScope），
	// 而审批是逐调用内联（批准与执行之间 ctx 不可变），revision 的绑定事实由
	// 执行审计记录；进哈希反而让计划/执行哈希永远对不上。
	WorkspaceRevision uint64 `json:"workspace_revision,omitempty"`
	// Mode 是本次执行的强制档位。
	Mode SandboxMode `json:"mode"`
	// Desktop 声明是否需要隔离桌面（desktop 类工具；空 = 不需要）。
	Desktop string `json:"desktop,omitempty"`
}

// SandboxCommand 是 provider 要启动的一条命令（argv 形态；shell 与方言解析是
// 工具域的判据，进入 provider 前已经定死）。
type SandboxCommand struct {
	// Path / Args 是可执行文件与参数（argv[0] 已对齐 Path）。
	Path string   `json:"-"`
	Args []string `json:"-"`
	// Dir 是启动目录（provider 会与 Spec.Workdir 核对，不一致拒绝——
	// "cmd.Dir 正确"不等于沙箱，但"cmd.Dir 错了"一定不是沙箱）。
	Dir string `json:"-"`
	// Stdin 是数据通道（与命令正文正交；nil = 不设 stdin）。
	Stdin io.Reader `json:"-"`
	// Stdout / Stderr 是输出目的地（nil = provider 建 pipe，调用方从
	// SandboxProcess 读）。
	Stdout io.Writer `json:"-"`
	Stderr io.Writer `json:"-"`
}

// SandboxExit 是一次沙箱执行的终态。
type SandboxExit struct {
	ExitCode int `json:"exit_code"`
	// TimedOut = 执行预算耗尽，provider 已终止整棵树。
	TimedOut bool `json:"timed_out,omitempty"`
	// Canceled = 调用方 ctx 取消（用户"停止"或会话销毁），非命令自身退出码。
	Canceled bool `json:"canceled,omitempty"`
}

// SandboxCapabilities 报告 provider **实际实施**的隔离能力（探测与执行后审计共用
// 一个形状，杜绝"UI 说已隔离、执行层没隔离"）。它与旧 backend/limit/gate 的同名
// 结构刻意不同形：新的报告只说事实，不把"cwd 对了"说成"隔离了"。
type SandboxCapabilities struct {
	// Provider 是实际实施的 provider 名（auto 解析后的具体值）。
	Provider string `json:"provider"`
	// Isolation 是实际档位：strict 请求成功实施时 = "strict"；native 策略 = "cwd_gate"。
	Isolation string `json:"isolation"`
	// Filesystem 报告越界文件访问是否被 OS 级阻止（false = 仅路径门禁，进程自身
	// 仍可越界——诚实口径）。
	Filesystem bool `json:"filesystem"`
	// Network 报告网络是否被 OS 级阻止/过滤（false = 未限制）。
	Network bool `json:"network"`
	// NetworkAllowlist 报告"按名单放行"的细粒度网络过滤是否被实施
	// （v1 无 provider 实施；AppContainer/bwrap 都是全断网级）。
	NetworkAllowlist bool `json:"network_allowlist,omitempty"`
	// EnvScrubbed 报告凭据类环境变量已清洗。
	EnvScrubbed bool `json:"env_scrubbed"`
	// ResourceLimits 报告资源上限是否被实施。
	ResourceLimits bool `json:"resource_limits"`
	// PrivilegesStripped 报告管理员权限已剥离（Windows 受限令牌）。
	PrivilegesStripped bool `json:"privileges_stripped"`
	// Degraded = 实际能力低于 Spec 要求（strict 下 Degraded=true 不可能发生——
	// 那是 fail closed；它只出现在 cwd_gate 档的如实标注）。
	Degraded bool `json:"degraded,omitempty"`
	// Reason 是 Degraded / 拒绝的人类可读原因（不携带命令正文与路径以外内容）。
	Reason string `json:"reason,omitempty"`
}

// ExecutionClass 是工具的**执行副作用分类**（plan.md 工具分类表）。它决定该工具
// 进哪条执行通道（要不要进程、要不要沙箱、strict 下给不给跑）。每个注册工具必须
// 有分类；未分类（unknown）在 strict 下拒绝。
type ExecutionClass string

const (
	// ExecutionClassPure 纯进程内计算：无宿主副作用（内存查询、格式化）。
	ExecutionClassPure ExecutionClass = "pure"
	// ExecutionClassWorkspaceRead 只读工作区文件面。
	ExecutionClassWorkspaceRead ExecutionClass = "workspace_read"
	// ExecutionClassWorkspaceWrite 写工作区文件面。
	ExecutionClassWorkspaceWrite ExecutionClass = "workspace_write"
	// ExecutionClassProcess 启动本机进程（bash / bash_bg）。
	ExecutionClassProcess ExecutionClass = "process"
	// ExecutionClassNetwork 主动访问网络（下载、联网检索、包安装）。
	ExecutionClassNetwork ExecutionClass = "network"
	// ExecutionClassDesktop 操作共享桌面（computer_*）。
	ExecutionClassDesktop ExecutionClass = "desktop"
	// ExecutionClassRemote 在远端执行面运行（SSH 通道上的工具调用）。
	ExecutionClassRemote ExecutionClass = "remote"
	// ExecutionClassUnknown 未声明副作用的动态工具（MCP / 插件注入）：strict 下拒绝。
	ExecutionClassUnknown ExecutionClass = "unknown"
)

// ExecutionSummary 是一次执行**实际实施能力**的审计/回执摘要：随工具回执与
// 审批卡可见，让"UI 说已隔离"与"执行层真隔离"变成同一份事实。
type ExecutionSummary struct {
	Provider      string        `json:"provider"`
	Isolation     string        `json:"isolation"`
	NetworkPolicy NetworkPolicy `json:"network_policy,omitempty"`
	EnvScrubbed   bool          `json:"env_scrubbed,omitempty"`
	Degraded      bool          `json:"degraded,omitempty"`
	Reason        string        `json:"reason,omitempty"`
	// PolicyHash 是 SandboxSpec 的稳定短哈希：审批卡与执行审计用它核对
	// "批准的组合"与"执行的组合"是否同一条（改动任一字段 → 哈希变 → 重新审批）。
	PolicyHash string `json:"policy_hash,omitempty"`
	// WorkspaceRevision 是执行时的工作区绑定版本（M-C 审计锚；见 SandboxSpec
	// 同名字段的取舍注记）。
	WorkspaceRevision uint64 `json:"workspace_revision,omitempty"`
}

// SandboxConfigError 是沙箱配置值的结构化错误（写入侧 fail closed）。
type SandboxConfigError struct {
	Field  string
	Value  string
	Reason string
}

func (e *SandboxConfigError) Error() string {
	return "sandbox: " + e.Field + " " + e.Value + ": " + e.Reason
}

// CapabilityError 是"要求的隔离能力当前平台无法提供"的结构化错误
// （strict 档 fail closed 的唯一出口；调用方按 errors.Is 归类）。
type CapabilityError struct {
	Provider string
	// Required 是要求的档位；Missing 是缺失的能力清单（可读短语）。
	Required string
	Missing  []string
}

func (e *CapabilityError) Error() string {
	return "sandbox: provider " + e.Provider + " 无法实施 " + e.Required + " 要求的能力：" + strings.Join(e.Missing, "、")
}
