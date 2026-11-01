package boot

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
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

// protoVersion 是本进程对外声明的线协议版本，唯一声明点在 contract/hub（决策 D25）。
//
// 这里只是给 boot 内部三个读者（--version 的 proto 行、--health 的 proto_version、
// hub 装配的握手前置校验）一个同包名字，不再自带字面量——P0 期间为避开与并行工作项
// wi-p0-contract 的重复定义曾放同值占位，合并后已改回引用契约常量。
const protoVersion = contracthub.ProtoVersion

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

	// 运行时输入（P2 起宿主真的需要它们）：
	//   StorePath —— 数据根下的 sessions 目录（与主程序 `-store` 同口径）；
	//   SessionID —— 本进程承载的会话（一会话一进程）；
	//   PipePath  —— 板的管道（空则用默认管道）；
	//   StateDir  —— install_id 的派生根（必须与 hub 同一个）。
	//   StartedAt —— 进程启动时刻（冷启动读数的起点，由入口给）。
	StorePath string
	SessionID string
	PipePath  string
	StateDir  string
	StartedAt time.Time

	Out    io.Writer // 装配回显（stdout）
	ErrOut io.Writer // 警告（stderr）
}

// SessiondApp 是一次 sessiond 装配的产物。
//
// P0 只做参数校验与装配回显：宿主主循环（register/append/deliver）随 P2
// （wi-p2-host）、subsession 装配生效随 P2（wi-p2-sub）交付。
type SessiondApp struct {
	opts SessiondOptions

	assembly *SessionAssembly
	host     *SessiondHost

	shutdownOnce sync.Once
	shutdownErr  error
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

// Serve 是宿主主循环：装配一个会话 → 连板注册 → 收 host.deliver 跑回合。
//
// 无窗口：这里不起任何前端（`boot.Run` 的 TUI/GUI 装配不参与）。
func (a *SessiondApp) Serve() error {
	a.opts.echo()
	if a.opts.Role != SessiondRoleSession {
		// subsession 装配随 wi-p2-sub（复用同一二进制，但不是本工作项）。
		return fmt.Errorf("%w（subsession 装配随 wi-p2-sub）", ErrRuntimeNotWired)
	}
	if strings.TrimSpace(a.opts.SessionID) == "" {
		return errors.New("boot: 宿主缺少 --session-id（一会话一进程：必须指名承载哪个会话）")
	}
	if strings.TrimSpace(a.opts.StorePath) == "" {
		return errors.New("boot: 宿主缺少 -store（数据根）：不落盘的宿主等于把会话做成一次性的")
	}
	assembly, err := RunSessionAssembly(a.opts.StorePath)
	if err != nil {
		return err
	}
	a.assembly = assembly
	dataRoot := filepath.Dir(a.opts.StorePath)
	host, err := RunHost(HostOptions{
		PipePath: a.opts.PipePath, StateDir: a.opts.StateDir,
		SessionID: a.opts.SessionID, DataRoot: dataRoot,
		Turn:      &EngineTurnRunner{Engine: assembly.Engine},
		Inflight:  FileInflightStore{DataRoot: dataRoot},
		StartedAt: a.opts.StartedAt,
		Out:       a.opts.Out,
		ErrOut:    a.opts.ErrOut,
	})
	if err != nil {
		_ = a.Shutdown()
		return err
	}
	a.host = host
	if rss, rssErr := readRSSBytes(); rssErr == nil {
		fmt.Fprintf(a.opts.Out, "常驻 RSS：%.1fMB（装完一个 Service + 空会话）\n", float64(rss)/(1<<20))
	} else {
		fmt.Fprintf(a.opts.ErrOut, "[sessiond] RSS 读数失败: %v\n", rssErr)
	}
	serveErr := host.Serve()
	// 收尾顺序：先 drained → deregister（Shutdown 内部），再释放装配。
	if shutdownErr := a.Shutdown(); shutdownErr != nil && serveErr == nil {
		serveErr = shutdownErr
	}
	if errors.Is(serveErr, ErrHostStopped) {
		return nil
	}
	return serveErr
}

// Shutdown 释放装配期资源（幂等）：宿主先收尾（drained/deregister），再关装配。
func (a *SessiondApp) Shutdown() error {
	a.shutdownOnce.Do(func() {
		var failures []error
		if a.host != nil {
			failures = append(failures, a.host.Shutdown("宿主进程退出"))
			a.host = nil
		}
		if a.assembly != nil {
			a.assembly.Close()
			a.assembly = nil
		}
		a.shutdownErr = errors.Join(failures...)
	})
	return a.shutdownErr
}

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
