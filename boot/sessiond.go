package boot

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// sessiond 的角色与档位常量。取值与实施规格 §1 D2/D3 一致，不接受其它拼写。
const (
	SessiondRoleSession    = "session"
	SessiondRoleSubsession = "subsession"

	SessiondKindSubagent = "subagent"
	SessiondKindTeammate = "teammate"

	ToolsPolicyReadOnly  = "readonly"
	ToolsPolicyReadWrite = "readwrite"
)

// protoVersion 是本进程对外声明的线协议版本（P0 占位）。
//
// 为什么不直接 import：协议版本的唯一常量属 contract/hub.ProtoVersion（决策 D25），
// 而 contract/hub 由并行工作项 wi-p0-contract 交付；在它合并前从 boot 里引用同一份
// 定义，会在两个工作项之间制造重复定义/合并冲突。所以这里先放同值占位，
// 四个产物仍只认这一个声明点（--version 的 proto 行与 --health 的 proto_version）。
// TODO(P1): 改为 contract/hub.ProtoVersion（等 wi-p0-contract 合并后删除本占位）。
const protoVersion = 1

// SessiondOptions 是 seelex-sessiond 一次装配的全部输入。
//
// 逐项对应既有 TeamMember 字段（contract/dto/agentteam.go），不新造语义：
// Plugins→TeamMember.Plugins、SystemPrompt(File)→SystemPrompt、ToolsPolicy→ToolsPolicy、
// PermissionGroups→PermissionGroups、ModelPolicy→ModelPolicy，SpecPath 是以上全部的
// 打包形式。校验放在这里而不是 infra/（infra 只解析，见 infra-binaries-and-entries §2）。
type SessiondOptions struct {
	Version          string // internal/buildinfo.Version（ldflags 注入）
	Role             string // session|subsession，缺省 session
	ParentUPID       string // subsession 必填
	Kind             string // subagent|teammate，缺省 subagent
	Plugins          []string
	SystemPromptFile string
	SystemPrompt     string // 仅调试
	ToolsPolicy      string
	PermissionGroups []string // <group>:<rwx>，可重复
	ModelPolicy      string
	SpecPath         string

	Out    io.Writer // 装配回显（stdout）
	ErrOut io.Writer // 警告（stderr）
}

// SessiondApp 是一次 sessiond 装配的产物。
//
// P0 只做参数校验与装配回显：宿主主循环（register/append/deliver）随 P2
// （wi-p2-host）、subsession 装配生效随 P2（wi-p2-sub）交付。
type SessiondApp struct {
	opts SessiondOptions
}

// RunSessiond 校验并装配一个会话宿主。
func RunSessiond(opts SessiondOptions) (*SessiondApp, error) {
	// 先记下"人显式给了哪些装配参数"：填缺省值之后 ToolsPolicy 之类的恒非空，
	// 用它判断 --spec 是否与单参数并存就会永远为真。
	explicitWiring := opts.hasSubsessionWiring()
	normalized, err := normalizeSessiond(opts)
	if err != nil {
		return nil, err
	}
	normalized.warn(explicitWiring)
	return &SessiondApp{opts: normalized}, nil
}

// Serve 是宿主主循环。P0 显式失败，不空转。
func (a *SessiondApp) Serve() error {
	a.opts.echo()
	return fmt.Errorf("%w（宿主主循环随 P2 交付）", ErrRuntimeNotWired)
}

// Shutdown 释放装配期资源（P2 起：lease 释放、事件尾刷盘）。
func (a *SessiondApp) Shutdown() error { return nil }

// Health 返回本进程自检读数。
func (a *SessiondApp) Health() Health {
	return NewHealth("seelex-sessiond", a.opts.Version, false,
		"宿主主循环不在此版本内：register/append/deliver 随 P2（wi-p2-host），subsession 装配随 P2（wi-p2-sub）",
		"role="+a.opts.Role+" kind="+a.opts.Kind)
}

// normalizeSessiond 填缺省值并做全部校验。错误文案一律指出"哪个参数、为什么不许"。
func normalizeSessiond(opts SessiondOptions) (SessiondOptions, error) {
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.ErrOut == nil {
		opts.ErrOut = os.Stderr
	}
	if opts.Version == "" {
		return opts, errors.New("boot: sessiond 缺少 Version（应由入口传入 internal/buildinfo.Version）")
	}
	opts.Role = orDefault(strings.TrimSpace(opts.Role), SessiondRoleSession)
	opts.Kind = orDefault(strings.TrimSpace(opts.Kind), SessiondKindSubagent)
	opts.ToolsPolicy = orDefault(strings.TrimSpace(opts.ToolsPolicy), ToolsPolicyReadOnly)
	opts.ParentUPID = strings.TrimSpace(opts.ParentUPID)

	if opts.Role != SessiondRoleSession && opts.Role != SessiondRoleSubsession {
		return opts, fmt.Errorf("--role=%q 非法：只接受 session|subsession", opts.Role)
	}
	if opts.Kind != SessiondKindSubagent && opts.Kind != SessiondKindTeammate {
		return opts, fmt.Errorf("--kind=%q 非法：只接受 subagent|teammate", opts.Kind)
	}
	if opts.ToolsPolicy != ToolsPolicyReadOnly && opts.ToolsPolicy != ToolsPolicyReadWrite {
		return opts, fmt.Errorf("--tools-policy=%q 非法：只接受 readonly|readwrite", opts.ToolsPolicy)
	}
	if opts.Role == SessiondRoleSubsession && opts.ParentUPID == "" {
		return opts, errors.New("--role=subsession 必须带 --parent-upid（subsession 不许无父）")
	}
	if opts.Role == SessiondRoleSession {
		if opts.ParentUPID != "" {
			return opts, errors.New("--parent-upid 只用于 --role=subsession")
		}
		if opts.Kind == SessiondKindTeammate {
			return opts, errors.New("--kind=teammate 只用于 --role=subsession")
		}
		if opts.hasSubsessionWiring() {
			return opts, errors.New("--plugin/--system-prompt*/--spec 只用于 --role=subsession")
		}
	}
	if len(opts.Plugins) > 0 && opts.Kind != SessiondKindTeammate {
		return opts, errors.New("--plugin 只用于 --kind=teammate（subagent 继承宿主装配；插件也不得放宽权限）")
	}
	if opts.SystemPrompt != "" && opts.SystemPromptFile != "" {
		return opts, errors.New("--system-prompt 与 --system-prompt-file 互斥（生产用文件，--spec 优先于两者）")
	}
	for _, group := range opts.PermissionGroups {
		if err := validatePermissionGroup(group); err != nil {
			return opts, err
		}
	}
	return opts, nil
}

func (o SessiondOptions) hasSubsessionWiring() bool {
	return len(o.Plugins) > 0 || o.SystemPromptFile != "" || o.SystemPrompt != "" ||
		o.SpecPath != "" || len(o.PermissionGroups) > 0 || o.ModelPolicy != ""
}

// warn 打印那些"能用但不该在生产用"的选择（不阻断启动）。
// explicitWiring 是"人显式给了单参数"（填缺省值之前算出来的），用于判断 --spec 是否被单参数包围。
func (o SessiondOptions) warn(explicitWiring bool) {
	if o.SystemPrompt != "" {
		fmt.Fprintln(o.ErrOut, "[sessiond] 警告：--system-prompt 内联提示词会暴露在进程列表（任务管理器/WMI 可读），仅供调试；生产请用 --system-prompt-file 或 --spec")
	}
	if o.SpecPath != "" && explicitWiring {
		fmt.Fprintf(o.ErrOut, "[sessiond] 警告：--spec=%s 与单参数同时出现，以 --spec 为准，单参数被忽略（不做静默合并）\n", o.SpecPath)
	}
}

// echo 打印一份装配回显：P0 没有运行时，这是"参数确实被读懂"的唯一证据。
func (o SessiondOptions) echo() {
	fmt.Fprintf(o.Out,
		"sessiond 装配：role=%s kind=%s parent=%s tools=%s model=%s prompt=%s spec=%s plugins=[%s] permission_groups=[%s]\n",
		o.Role, o.Kind, orDash(o.ParentUPID), o.ToolsPolicy, orDash(o.ModelPolicy),
		o.promptSource(), orDash(o.SpecPath), strings.Join(o.Plugins, ","), strings.Join(o.PermissionGroups, ","))
}

func (o SessiondOptions) promptSource() string {
	switch {
	case o.SpecPath != "":
		return "spec"
	case o.SystemPromptFile != "":
		return "file:" + o.SystemPromptFile
	case o.SystemPrompt != "":
		return "inline(debug)"
	default:
		return "inherit"
	}
}

// validatePermissionGroup 只认 <group>:<bits>，bits ⊆ rwx（与仓库权限模型的 rwx 一致）。
func validatePermissionGroup(group string) error {
	name, bits, ok := strings.Cut(strings.TrimSpace(group), ":")
	if !ok || name == "" || bits == "" {
		return fmt.Errorf("--permission-group=%q 非法：要求 <group>:<rwx>", group)
	}
	for _, b := range bits {
		if b != 'r' && b != 'w' && b != 'x' {
			return fmt.Errorf("--permission-group=%q 非法：权限位只接受 r/w/x，收到 %q", group, string(b))
		}
	}
	return nil
}

func orDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func orDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}
