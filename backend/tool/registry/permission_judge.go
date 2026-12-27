package registry

// permission_judge.go —— 权限 v2（S2）：把**判定**切到上游 `defaultpolicy.Judge`。
//
// 事实源：docs/arch/permission-model-v2.md §1.4（声明/调用期）、§2.3（数据流）、
// §4.2（矩阵）、§5（验证）；里程碑见 docs/arch/permission-v2-program.md §2.3。
//
// 本文件只做**接线**，不实现判据：Judge（Effect 允许表 / 可写根 / 逃逸 / AlwaysAsk /
// 审批旋钮）与词表全部在上游 `tools/permission/defaultpolicy`。这里回答三个问题：
//
//	Decl  工具是什么（静态声明表 + 运行时动态叠加层，唯一读面是 RegistryState.ToolDecl）
//	Env   这次调用在哪（会话模式 / mandate、可写根、实际目标、命令正文）
//	谁来断  主代理面 → Judge；被委派面 → Judge + Ask 折成 Deny（执行面没有人类在环）
//
// 与旧层的关系：S2 只把判定切到 Judge（旧层代码保留、不再参与判定）；S3a 已删除
// 主体层 / 位运算 / 向量层——`Enforce`、`ToolFaceForSubject`、`callVector` 一类的
// 判据面都不在了。`gate()` 的 `Enforcer` 恒为 nil，`Policy` 永远返回
// allow/ask/deny（Judge 从不返回 pass），因此 Checker 与 Enforcer 都到不了。
// 规则表、`TierVector` 与 Checker 壳已在 S3b 删除；档位键的读面保留到 S4 与
// 四模式入口同批替换。
//
// 两条不可退让的行为：
//   - 被委派面零审批卡：Judge 的 ask 在 delegated 面折成 deny，由 Middleware 的
//     AccessRefusal 落成结构化理由（permission_worker_gate.go）。
//   - AlwaysAsk 结构性不可绕过：Judge 自己返回 ask（不依赖框架 lift），delegated
//     面照样折成 deny。

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	"github.com/RedHuang-0622/Seele/tools/permission/defaultpolicy"
	"github.com/RedHuang-0622/seelex/backend/limit/policy"
)

// delegatedDenyAsk 是**被委派执行面**的策略外壳：把 Judge 的 ask 折成 deny。
//
// 为什么需要它（而不是依赖 Approval==nil）：执行面零审批卡是产品不变量，不能
// 只靠"恰好没装审批处理器"这条装配细节。折成 deny 之后，无论宿主是否误装
// Approval，被委派者都不会开出一张卡；拒绝理由（reason code）原样保留，最终由
// Middleware 的 AccessRefusal 落成一行结构化结论。
type delegatedDenyAsk struct {
	inner toolspermission.Policy
}

// Decide 实现 permission.Policy。
func (p delegatedDenyAsk) Decide(ctx context.Context, call toolspermission.Call) toolspermission.Decision {
	decision := p.inner.Decide(ctx, call)
	if decision.Outcome == toolspermission.ActionAsk {
		return toolspermission.Decision{Outcome: toolspermission.ActionDeny, Reason: decision.Reason}
	}
	return decision
}

// desktopDeny 是**宿主策略外壳**：会话的「允许操作电脑」关着时，把声明含 Desktop
// 效果的调用直接 deny。
//
// 它不是第五个模式，也不改上游判定：上游沙箱允许表里只有 full_access 含 Desktop，
// 但产品要表达"完全访问但不操控电脑"（ModeFull + 开关关）。因此这一层在 Judge 之外
// 收窄，与 delegatedDenyAsk 同层；组合顺序是 desktop 先于 ask→deny——Desktop 调用
// 无论 Judge 会 allow 还是 ask，关闭时都直接拒绝，不会开卡。
type desktopDeny struct {
	inner toolspermission.Policy
	decl  func(name string) (defaultpolicy.Decl, bool)
}

// Decide 实现 permission.Policy。
func (p desktopDeny) Decide(ctx context.Context, call toolspermission.Call) toolspermission.Decision {
	if decl, ok := p.decl(call.Name); ok && decl.Effect&defaultpolicy.Desktop != 0 {
		return toolspermission.Decision{Outcome: toolspermission.ActionDeny, Reason: "desktop_not_allowed"}
	}
	return p.inner.Decide(ctx, call)
}

// judgePolicy 组装本调用的判定插件：主代理面就是 Judge，被委派面再套一层
// "ask → deny"；「允许操作电脑」关着时再外套 desktopDeny（被委派面同样受限）。
func (state *PermissionGate) judgePolicy(sessionID string, delegated bool) toolspermission.Policy {
	judge := defaultpolicy.Judge{
		Decl: state.declLookup,
		Env:  state.judgeEnv(sessionID, delegated),
	}
	var pol toolspermission.Policy = judge
	if delegated {
		pol = delegatedDenyAsk{inner: judge}
	}
	if !state.allowDesktop(sessionID) {
		pol = desktopDeny{inner: pol, decl: state.declLookup}
	}
	return pol
}

// allowDesktop 读会话的「允许操作电脑」开关：注入了读面就用注入的（组合根可覆盖），
// 否则读本门的会话槽。两者都拿不到 = false（fail-closed）。
func (state *PermissionGate) allowDesktop(sessionID string) bool {
	state.mu.RLock()
	reader := state.AllowDesktopFor
	state.mu.RUnlock()
	if reader != nil {
		return reader(sessionID)
	}
	return state.AllowDesktopForSession(sessionID)
}

// allowNet 读会话的「允许联网」开关：注入了读面就用注入的（组合根可覆盖），
// 否则读本门的会话槽。两者都拿不到 = false（fail-closed）。
//
// 它是上游 Env.AllowNet 的**唯一**宿主取值点：沙箱效果表（哪些档能出网）只有
// defaultpolicy.SandboxMode.Effects 一份，本包不复制那张表。
func (state *PermissionGate) allowNet(sessionID string) bool {
	state.mu.RLock()
	reader := state.AllowNetFor
	state.mu.RUnlock()
	if reader != nil {
		return reader(sessionID)
	}
	return state.AllowNetForSession(sessionID)
}

// declLookup 是"工具 → 声明"的唯一读面：优先用注册表注入的读面（静态表 + 动态
// 叠加层，见 RegistryState.ToolDecl），未注入时退回静态表（纯判定装配 / 测试桩）。
func (state *PermissionGate) declLookup(name string) (defaultpolicy.Decl, bool) {
	state.mu.RLock()
	resolver := state.Declarations
	state.mu.RUnlock()
	if resolver != nil {
		return resolver(name)
	}
	return policy.LookupToolDecl(name)
}

// judgeEnv 返回本调用的 Env 解析器。class / sessionID / delegated 在 Middleware
// 入口已经确定，闭包捕获它们——Judge 的 EnvFunc 契约要求确定性、无副作用，且
// 不允许自己再去猜"这是谁在调用"。
func (state *PermissionGate) judgeEnv(sessionID string, delegated bool) defaultpolicy.EnvFunc {
	return func(ctx context.Context, call toolspermission.Call) defaultpolicy.Env {
		env := state.knobsFor(ctx, sessionID, delegated)
		env.Roots = state.writableRoots(ctx)

		decl, ok := state.declLookup(call.Name)
		if !ok {
			// Judge 已在 Env 之前因"未声明"拒绝；这里只是不猜目标。
			return env
		}
		env.Command = commandArgFor(decl, call.ArgsJSON)
		env.Opaque = len(decl.PathArgs) == 0 &&
			decl.Effect&(defaultpolicy.FSWrite|defaultpolicy.Proc) != 0
		if decl.Effect&defaultpolicy.Proc != 0 {
			// 命令正文里的逃逸构造（子壳 / 解释器 / 下载即执行）在任何模式都拒绝：
			// Judge 自己也会用同一分类器，这里把宿主的结论先写进 Env，语义一致。
			escapes, destructive := defaultpolicy.ClassifyExec(env.Command)
			switch {
			case escapes:
				env.Escapes = true
			case destructive && delegated:
				// 被委派面没有人类：mandate 的 Approval=never 会让 Judge 在风险判定
				// **之前**就 allow，于是 `rm -rf /` 这类破坏性命令会被放行。旧实现靠
				// 规则层的硬 deny 兜住；规则层已在 S2 退场，这里补上等价边界——
				// 破坏性命令在被委派面按"逃逸"处理：沙箱拒绝 + 结构化理由，零审批卡。
				env.Escapes = true
			}
		}
		if len(decl.PathArgs) > 0 {
			targets, escaped := state.resolveTargets(ctx, decl, call.ArgsJSON)
			env.Targets = targets
			if escaped {
				// 路径解析失败（越界 / 无法落到项目根）就是宿主的逃逸证据：
				// 不猜"大概在里面"，直接交给 Judge 的 escapes 分支拒绝。
				env.Escapes = true
			} else if decl.Effect&defaultpolicy.FSWrite != 0 && len(targets) > 0 && state.allowsUnboundAbsolute(ctx) {
				// 无工作区（仅 fallback 沙箱）会话的显式绝对路径写操作：
				// 将各目标的父目录纳入本次判定根，交由正常审批策略（confirm 弹窗/auto_high/plan）裁决，
				// 避免在 Judge 阶段误报 outside_roots；显式绑定项目不会进入本分支。
				roots := make([]string, 0, len(env.Roots)+len(targets))
				roots = append(roots, env.Roots...)
				for _, target := range targets {
					if filepath.IsAbs(target) {
						roots = append(roots, filepath.Dir(target))
					}
				}
				env.Roots = roots
			}
		}
		return env
	}
}

// modeFor 解析会话当前的四模式。优先级（高 → 低）：
//
//  1. 旧配置 PermissionConfig.Mode=full_access：这是文档里的"整套权限系统关闭"
//     开关（S5 迁移前继续有效），按完全访问表达，逐字保留旧语义；
//  2. 注入的模式读面（ModeFor）——它是**唯一模式读面**；
//  3. 未注入时按本门的会话选择折算：四模式原样、旧档位经
//     policy.ProfileForLegacyTierMode（唯一映射实现）折成模式。
func (state *PermissionGate) modeFor(sessionID string) defaultpolicy.Mode {
	if state.configSnapshot().Mode == toolspermission.ModeFullAccess {
		return defaultpolicy.ModeFull
	}
	state.mu.RLock()
	reader := state.ModeFor
	state.mu.RUnlock()
	if reader != nil {
		if mode := reader(sessionID); mode.Valid() {
			return mode
		}
		return defaultpolicy.ModeConfirm
	}
	return policy.ProfileValueMode(state.PermissionProfileFor(sessionID))
}

// DelegationParentMode 是给**派发期父子封顶**用的模式读面：返回"这个会话（这次派发的
// 父会话）按什么模式判"。
//
// 它一行转发到 modeFor——不另写判据：父档必须与父自己身上真正生效的那一档逐字相同
// （含旧的 full_access 配置开关与会话级选择），否则"父按 full 判、子却被 confirm 封"
// 就是两份事实。组合根把它注入 Router.Deps.ParentPermissionMode。
func (state *PermissionGate) DelegationParentMode(sessionID string) defaultpolicy.Mode {
	return state.modeFor(sessionID)
}

// knobsFor 回答"这次调用按哪两个旋钮判"：
//
//	主代理面  会话模式（PermissionProfileFor → 四模式 / 旧档位经 ProfileForLegacyTierMode）
//	被委派面  mandate：沙箱档取自派工单（delegatedPlane.Sandbox）；**父会话的权限档**
//	          （delegatedPlane.ParentCap，空 = 不设上限）在这里解成 Preset，两格都由
//	          它定：沙箱取更严的一档、审批档就是父档预设里的那一档
//
// 被委派面的沙箱档在派发时钉死（readonly → read_only，其余 → workspace_write），
// 与工具面（ToolFaceForContext）读同一份值：把只读员工面写成"能写"、或判定放行
// 只读员工的写，都是语义漂移。
//
// **审批不再是独立旋钮**（2026-12-07 用户裁决："派出的工单下面审批挡位直接干掉不用，
// 跟着权限档来"）：无父上限时它恒为 ApprovalNever（执行面零审批卡）；有父上限时它
// 取父档预设里的那一格——父档 confirm/plan/auto_high 的子代理，危险调用会被 Judge
// 判成 ask，再由既有的 delegatedDenyAsk 折成 **deny**。这是"子不得替父会话偷偷批"
// 的唯一落点，也是"零卡"不变量的一部分：处置永远是拒，不是弹卡等人。
//
// 判定面**自己算**（不走 DelegatedMandateAudit 那条 delegatedMandate）：
// 用户裁决要求"解耦的东西直接不抽象出来一个共用函数"，一致性由测试钉住。
//
// 网络开关（AllowNet）是**会话级产品开关**（默认关）：宿主只负责把它的取值送进
// 上游 Env。沙箱效果表仍只有上游一份——workspace_write 只在 netEnabled 时含 Net、
// read_only 永不含 Net、full_access 恒含 Net；被委派面恒 false（执行面不得出网）。
func (state *PermissionGate) knobsFor(ctx context.Context, sessionID string, delegated bool) defaultpolicy.Env {
	if delegated {
		// mandate 是**派发时的授权契约**（docs/arch/permission-model-v2.md §1.4）：
		// 沙箱内全权、零审批；越界由 Judge 的可写根 / 效果表拒绝。
		plane, _ := delegatedPlaneFromContext(ctx)
		sandbox := plane.Sandbox
		if sandbox == "" {
			sandbox = defaultpolicy.SandboxWorkspaceWrite
		}
		approval := defaultpolicy.ApprovalNever
		// 父子封顶：父会话的**权限档**（四模式 id）→ Preset → 两格。认不出的档
		// fail-closed 到最严（confirm → read_only × all）：上限被搬丢了不能读成
		// "没有上限"。
		if mode, ok := parentCapFromString(plane.ParentCap); ok {
			preset, err := defaultpolicy.PresetFor(mode)
			if err != nil {
				preset, _ = defaultpolicy.PresetFor(defaultpolicy.ModeConfirm)
			}
			sandbox = stricterSandbox(sandbox, preset.Sandbox)
			approval = preset.Approval
		}
		return defaultpolicy.Env{
			Sandbox: sandbox,
			// 被委派面恒不出网：执行面没有人类在环，派工单也不授权对外投递。
			// 这里是**唯一**的 delegated 分支取值点，别把它接到会话开关上。
			Approval: approval,
			AllowNet: false,
		}
	}
	preset, err := defaultpolicy.PresetFor(state.modeFor(sessionID))
	if err != nil {
		// PresetFor 只对闭集之外的模式报错；modeFor 已归一到闭集，这里防御性地
		// 落到最保守的一档。
		preset, _ = defaultpolicy.PresetFor(defaultpolicy.ModeConfirm)
	}
	return defaultpolicy.Env{
		Sandbox:  preset.Sandbox,
		Approval: preset.Approval,
		// 「允许联网」开关：会话级、默认关。workspace_write 档只有它为 true 时
		// 才含 Net（full_access 恒含、read_only 永不含——那两档由上游说了算）。
		AllowNet: state.allowNet(sessionID),
	}
}

// writableRoots 返回本次调用的可写根（绝对路径）。来源与工具 handler 同一份：
// worktree 节点用 SceneScope.WorkspaceID；其余按会话键取项目根（PathFactsFor）。
//
// 未接线（Paths == nil）时返回空：Judge 对"声明了写目标但没有任何可写根"的调用
// fail-closed（deny），绝不把"不知道根在哪"读成"随便写"。
func (state *PermissionGate) allowsUnboundAbsolute(ctx context.Context) bool {
	if state == nil {
		return false
	}
	state.mu.RLock()
	paths := state.Paths
	state.mu.RUnlock()
	if paths == nil || paths.AllowUnboundAbsolute == nil {
		return false
	}
	return paths.AllowUnboundAbsolute(ctx)
}

func (state *PermissionGate) writableRoots(ctx context.Context) []string {
	state.mu.RLock()
	paths := state.Paths
	state.mu.RUnlock()
	if paths == nil || paths.Roots == nil {
		return nil
	}
	return paths.Roots(ctx)
}

// resolveTargets 把声明的路径参数抽成**实际目标**并解析成绝对路径。
//
// 解析走与工具 handler 完全相同的实现（resolveScopedPath），因此"判定以为它要写
// 哪里"与"它真的写了哪里"不会分叉。任一目标解析失败即 escaped=true。
func (state *PermissionGate) resolveTargets(ctx context.Context, decl defaultpolicy.Decl, argsJSON string) ([]string, bool) {
	raw := pathArgsTargets(decl.PathArgs, argsJSON)
	if len(raw) == 0 {
		return nil, false
	}
	forWrite := decl.Effect&defaultpolicy.FSWrite != 0
	if !forWrite {
		// 读目标只是信息：Judge 只在 workspace_write × FSWrite 下用 Targets 做根校验，
		// 而读路径的严格解析（文件必须存在）会把"读一个将要创建的文件"变成策略拒绝。
		// 读路径的边界由路径门与工具 handler 自己承担。
		return raw, false
	}
	state.mu.RLock()
	paths := state.Paths
	state.mu.RUnlock()
	if paths == nil || paths.Resolve == nil {
		// 未接线：交给 Judge 按"不是绝对路径 / 不在根内"拒绝（fail-closed）。
		return raw, false
	}
	resolved := make([]string, 0, len(raw))
	escaped := false
	for _, target := range raw {
		absolute, err := paths.Resolve(ctx, target, forWrite)
		if err != nil {
			escaped = true
			continue
		}
		resolved = append(resolved, absolute)
	}
	return resolved, escaped
}

// commandArgFor 取 Proc 类工具的命令正文（只有声明含 Proc 时才读 command 入参；
// 其它工具一律空，避免把无关入参当成"命令"去分类）。
func commandArgFor(decl defaultpolicy.Decl, argsJSON string) string {
	if decl.Effect&defaultpolicy.Proc == 0 {
		return ""
	}
	var input struct {
		Command string `json:"command"`
	}
	if json.Unmarshal([]byte(argsJSON), &input) != nil {
		return ""
	}
	return strings.TrimSpace(input.Command)
}

// 编译期断言：被委派面的策略外壳仍是上游契约的实现。
var _ toolspermission.Policy = delegatedDenyAsk{}

// 编译期断言：桌面收窄外壳同样是上游 Policy（组合顺序变化时立刻编译失败）。
var _ toolspermission.Policy = desktopDeny{}

// 编译期钉子：Judge 必须仍是上游 Policy（声明切换时立刻编译失败）。
var _ toolspermission.Policy = defaultpolicy.Judge{}
