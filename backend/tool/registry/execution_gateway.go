package registry

// execution_gateway.go —— 工具执行网关：**所有带宿主副作用的进程类工具经这里执行**。
//
// 方案事实源：docs/2026-11-20-tool-sandbox-permission/plan.md。它回答三件事：
//  1. 端口（由消费方声明）：SandboxRunner / SandboxProcess——实现侧
//     （backend/limit/sandbox 的 Manager / Instance）结构满足，装配处放编译期断言钉住；
//  2. 一次执行的 SandboxSpec 构造（唯一构造入口 sandbox.BuildSpec）与策略哈希；
//  3. probe → fail-closed → start → wait 的统一顺序，以及"实际实施了什么"的
//     ExecutionSummary（回执与审计唯一读数，调用方不允许另算一份）。
//
// 顺序即安全语义（Chain of Responsibility 的单点）：权限判定在中间件层完成；
// 这里是"已经批准之后的执行"，strict 档能力不足在这里 fail closed。

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/RedHuang-0622/seelex/backend/limit/policy"
	"github.com/RedHuang-0622/seelex/backend/limit/sandbox"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// SandboxProcess 是一次沙箱执行体的消费方端口（实现侧形状见 sandbox.Instance）。
// 后台作业表保存它而不是裸 *exec.Cmd——本地进程、Windows 受限令牌进程、bwrap、
// seatbelt 共用同一生命周期。
type SandboxProcess interface {
	Wait() (dto.SandboxExit, error)
	Stop() error
	Close()
	Degraded() bool
}

// SandboxRunner 是沙箱执行面的消费方端口。相比 plan.md 的草图多一个能力返回值：
// "实际实施了什么"必须随启动返回（诚实审计），调用方不允许自己另算一份。
type SandboxRunner interface {
	Probe(ctx context.Context, spec dto.SandboxSpec) (dto.SandboxCapabilities, error)
	Start(ctx context.Context, spec dto.SandboxSpec, command dto.SandboxCommand) (SandboxProcess, dto.SandboxCapabilities, error)
}

// sandboxRunnerBridge 是实现侧（sandbox.Manager）到消费方端口的结构桥：
// 两边端口同形状（Wait/Stop/Close/Degraded 与 Probe/Start），桥只做接口值的一次
// 跨接口赋值，不是第二份实现。编译期断言钉住"结构满足"——实现侧形状一旦漂移，
// 这里先红。
//
// 为什么不把端口搬进 sandbox：端口由消费方声明（AGENTS.md §10.2 第 3 条）；
// 为什么不用包装 struct：同形状接口值可直接赋值，一行胜过一层。
type sandboxRunnerBridge struct{ manager *sandbox.Manager }

// Probe 转发探测。
func (b sandboxRunnerBridge) Probe(ctx context.Context, spec dto.SandboxSpec) (dto.SandboxCapabilities, error) {
	return b.manager.Probe(ctx, spec)
}

// Start 转发启动（Instance → SandboxProcess 的跨接口赋值在这里发生一次）。
func (b sandboxRunnerBridge) Start(ctx context.Context, spec dto.SandboxSpec, command dto.SandboxCommand) (SandboxProcess, dto.SandboxCapabilities, error) {
	instance, caps, err := b.manager.Start(ctx, spec, command)
	return instance, caps, err
}

// NewSandboxRunnerPort 把实现侧 Manager（backend/limit/sandbox）包成消费方端口
// ——组合根（backend/engine/assemble）的注入点。端口仍由本包声明；桥只做一次
// 跨接口赋值（结构满足，见 sandboxRunnerBridge 注释）。
func NewSandboxRunnerPort(manager *sandbox.Manager) SandboxRunner {
	return sandboxRunnerBridge{manager: manager}
}

// 编译期钉子：实现侧形状必须结构满足消费方端口（两份端口同形漂移先红）。
var (
	_ SandboxRunner  = sandboxRunnerBridge{}
	_ SandboxProcess = sandbox.Instance(nil)
)

// ExecutionRequest 是网关的一次执行请求（工具域已解析好的执行要素）。
type ExecutionRequest struct {
	// Tool / Class 是执行分类（判据在 backend/limit/policy.ExecutionClassForTool）。
	Tool  string
	Class dto.ExecutionClass
	// SessionID / ProjectID 是归属键（审计）。
	SessionID string
	ProjectID string
	// WorkspaceRoot 是本次执行的作用根（项目根 / worktree 根）。
	WorkspaceRoot string
	// WorkspaceRevision 是作用根的绑定版本（ProjectScope.RevisionFor；M-C 审计锚）。
	WorkspaceRevision uint64
	// Workdir 是命令启动目录（必须已过路径门）。
	Workdir string
	// ShellPath / ShellArgs 是最终 argv（shell 判据是工具域的 shell_fact，进网关前已定）。
	ShellPath string
	ShellArgs []string
	// Stdin / Stdout / Stderr 是 IO 通道（与命令正文正交）。
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// ExecutionResult 是同步执行的结果：终态 + 实际能力摘要。
type ExecutionResult struct {
	Exit         dto.SandboxExit
	Capabilities dto.SandboxCapabilities
	Summary      dto.ExecutionSummary
	// Degraded 报告执行体的终止能力退化（Job 挂不上等）。
	Degraded bool
}

// ExecutionGateway 是执行网关本体（Router 持有一份）。
type ExecutionGateway struct {
	runner SandboxRunner
	mode   dto.SandboxMode
}

// NewExecutionGateway 构造网关（runner 不允许为空：没有沙箱执行面就不执行进程类工具）。
func NewExecutionGateway(runner SandboxRunner, mode dto.SandboxMode) *ExecutionGateway {
	return &ExecutionGateway{runner: runner, mode: mode}
}

// Mode 返回网关的强制档位（诊断面）。
func (g *ExecutionGateway) Mode() dto.SandboxMode { return g.mode }

// Probe 探测"本次执行会被谁实施、能实施到什么程度"（诊断面；执行链内部不依赖它——
// Manager.Start 自带 probe + fail closed）。
func (g *ExecutionGateway) Probe(ctx context.Context, reqs ...ExecutionRequest) (dto.SandboxCapabilities, error) {
	spec := dto.SandboxSpec{Mode: g.mode, Network: dto.NetworkAll}
	if len(reqs) > 0 {
		spec = g.Spec(reqs[0])
	}
	return g.runner.Probe(ctx, spec)
}

// Spec 按执行要素构造 SandboxSpec（审批卡骨架与执行审计共用同一入口）。
func (g *ExecutionGateway) Spec(req ExecutionRequest) dto.SandboxSpec {
	return sandbox.BuildSpec(sandbox.SpecParts{
		SessionID:         req.SessionID,
		ProjectID:         req.ProjectID,
		WorkspaceRoot:     req.WorkspaceRoot,
		WorkspaceRevision: req.WorkspaceRevision,
		Network:           dto.NetworkAll, // 迁移期：网络边界由配置演进（strict 显式开启后为 none）
		Mode:              g.mode,
	})
}

// Summary 把探测/执行能力折成回执与审计摘要（唯一折算点）。
func (g *ExecutionGateway) Summary(spec dto.SandboxSpec, caps dto.SandboxCapabilities) dto.ExecutionSummary {
	return dto.ExecutionSummary{
		Provider:          caps.Provider,
		Isolation:         caps.Isolation,
		NetworkPolicy:     spec.Network,
		EnvScrubbed:       caps.EnvScrubbed,
		Degraded:          caps.Degraded,
		Reason:            caps.Reason,
		PolicyHash:        sandbox.PolicyHash(spec),
		WorkspaceRevision: spec.WorkspaceRevision,
	}
}

// Start 启动一条沙箱执行（后台链用：调用方自持 ctx 预算并驱动 Wait）。
// strict 不可用 = 结构化 CapabilityError（fail closed，不启动进程）。
func (g *ExecutionGateway) Start(ctx context.Context, req ExecutionRequest) (SandboxProcess, dto.ExecutionSummary, error) {
	if err := g.requireRunnable(req); err != nil {
		return nil, dto.ExecutionSummary{}, err
	}
	spec := g.Spec(req)
	command := dto.SandboxCommand{
		Path: req.ShellPath, Args: req.ShellArgs, Dir: req.Workdir,
		Stdin: req.Stdin, Stdout: req.Stdout, Stderr: req.Stderr,
	}
	proc, caps, err := g.runner.Start(ctx, spec, command)
	if err != nil {
		// CapabilityError 原样透传（调用方按 errors.Is 归类）；其余包装出执行链语义。
		if _, ok := err.(*dto.CapabilityError); ok {
			return nil, dto.ExecutionSummary{}, err
		}
		return nil, dto.ExecutionSummary{}, fmt.Errorf("%s: %w", req.Tool, err)
	}
	if proc == nil {
		// provider 契约违约（Start 成功却不给执行体）：按启动失败处理，绝不把 nil
		// 执行体往下传——那会在 Wait 处 panic，把"provider 有 bug"变成"工具崩溃"。
		return nil, dto.ExecutionSummary{}, fmt.Errorf("%s: provider %s 未返回执行体", req.Tool, caps.Provider)
	}
	return proc, g.Summary(spec, caps), nil
}

// Run 同步执行：启动 + 等终态 + 折算摘要。超时/取消**不是 error**——它们在
// Exit 的旗标里，调用方（工具语义）决定给模型的错误文案。
func (g *ExecutionGateway) Run(ctx context.Context, req ExecutionRequest) (ExecutionResult, error) {
	proc, summary, err := g.Start(ctx, req)
	if err != nil {
		return ExecutionResult{}, err
	}
	exit, waitErr := proc.Wait()
	result := ExecutionResult{
		Exit:     exit,
		Summary:  summary,
		Degraded: proc.Degraded(),
	}
	proc.Close()
	if waitErr != nil {
		return result, waitErr
	}
	return result, nil
}

// requireRunnable 是网关的**第一道闸**：进程类以外的执行不走沙箱 provider
// （进程内工具由各自的路径门/状态域负责）；未分类（unknown）工具在 strict 档
// 拒绝——"没说清副作用"本身就是拒绝的理由（fail closed）；desktop 类在 strict
// 档拒绝——隔离桌面 provider 尚未实施（plan 步骤 8 登记项），"没有隔离桌面还放行
// 桌面操作"等于把 strict 语义变成空话（fail closed）。
func (g *ExecutionGateway) requireRunnable(req ExecutionRequest) error {
	if g.mode != dto.SandboxStrict {
		return nil
	}
	switch req.Class {
	case dto.ExecutionClassUnknown:
		return fmt.Errorf("%s: 未声明副作用的工具在 strict 沙箱档下拒绝执行（%s）", req.Tool, StrictDenialUnknownClass)
	case dto.ExecutionClassDesktop:
		return fmt.Errorf("%s: 桌面操作需要隔离桌面 provider；strict 沙箱档下当前不可实施，拒绝执行（%s）", req.Tool, StrictDenialDesktopNoIsolation)
	}
	return nil
}

// strict 沙箱拒绝码词表（生成面与消费面共用同一份字面量——hub 侧 Worker 结算
// 的 blocked_permission 分类消费 IsStrictDenialReceipt，不复制第二套判据）。
const (
	StrictDenialUnknownClass       = "strict:unknown-deny"
	StrictDenialDesktopNoIsolation = "strict:desktop-no-isolation"
)

// IsStrictDenialReceipt 判定一段工具回执文本是否是 strict 沙箱的权限墙拒绝。
func IsStrictDenialReceipt(text string) bool {
	return strings.Contains(text, StrictDenialUnknownClass) ||
		strings.Contains(text, StrictDenialDesktopNoIsolation)
}

// plannedExecutionFor 构造一次调用的**计划执行面**（审批卡用：批准 = 批准完整组合）。
// 它与执行期同源（同一 Spec 构造入口 + 同一哈希判据），差别只在执行期才知道的
// workdir——哈希刻意不含 workdir（见 sandbox.PolicyHash）。
func (g *ExecutionGateway) plannedExecutionFor(req ExecutionRequest) PlannedExecution {
	spec := g.Spec(req)
	caps, err := g.runner.Probe(context.Background(), spec)
	if err != nil {
		// 探测失败也如实上卡：用户看到"这个 provider 当前不可用"比看到一张
		// 注定失败的卡有用。
		caps = dto.SandboxCapabilities{Provider: string(dto.SandboxProviderAuto), Degraded: true, Reason: "探测失败：" + err.Error()}
	}
	return PlannedExecution{
		Tool:          req.Tool,
		Class:         req.Class,
		Spec:          spec,
		Summary:       g.Summary(spec, caps),
		Mode:          g.mode,
		StrictCapable: err == nil && !caps.Degraded && caps.Isolation == string(dto.SandboxStrict),
	}
}

// PlannedExecution 是一次工具调用的计划执行面：随 ctx 送到审批卡，让人批准的
// 是"命令 + 沙箱组合"的整体（plan.md 权限强化点 2）。
type PlannedExecution struct {
	Tool  string
	Class dto.ExecutionClass
	// Spec / Summary 是计划形状（Spec 未含执行期才解析的 workdir）。
	Spec    dto.SandboxSpec
	Summary dto.ExecutionSummary
	// Mode 是网关档位；StrictCapable 报告该组合当前能否真正实施 strict。
	Mode          dto.SandboxMode
	StrictCapable bool
}

// plannedExecutionCtxKey 把计划执行面随调用 ctx 送到审批桥（boot/sessiondapp 读）。
type plannedExecutionCtxKey struct{}

// WithPlannedExecution 把计划执行面写进 ctx（权限中间件在判定前调用）。
func WithPlannedExecution(ctx context.Context, planned PlannedExecution) context.Context {
	return context.WithValue(ctx, plannedExecutionCtxKey{}, planned)
}

// PlannedExecutionFromContext 取回计划执行面（审批桥构造卡片用；没有 → ok=false，
// 读面显式显示"执行面未知"，不许自己编一张卡）。
func PlannedExecutionFromContext(ctx context.Context) (PlannedExecution, bool) {
	if ctx == nil {
		return PlannedExecution{}, false
	}
	planned, ok := ctx.Value(plannedExecutionCtxKey{}).(PlannedExecution)
	return planned, ok
}

// classForTool 是 policy.ExecutionClassForTool 的本包别名（判据唯一在 policy）。
func classForTool(toolName string) dto.ExecutionClass {
	return policy.ExecutionClassForTool(toolName)
}
