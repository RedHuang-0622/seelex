package registry

// 权限 v2（S3a）现状：本文件只剩 `delegatedExecutionPlane` / `AccessRefusal` /
// `refusalForDelegatedPlane` 三个**在用**符号（Middleware 的入口判定与拒绝落点），
// 外加 2026-12-07 的**父子封顶**（mandate 两旋钮 × 父上限）。位运算层的
// `workerVerdict` / `delegatedMandateVerdict` / `delegatedAuthoredCells` 已随退役的
// `Enforce` 删除——被委派面的判据是 mandate + `delegatedDenyAsk`（permission_judge.go）。

// permission_worker_gate.go —— **被委派执行面**（worker / teammate / subagent）的
// 裁决落点：免人类审批、越界即结构化拒绝。
//
// 2026-11-21 用户拍板：workeragent / teammate agent / 传统 subagent 的运行不应有
// 审批判定——审批卡要么污染上下文、要么阻塞任务回合；边界由 git worktree + agent
// 沙盒承担。
//
// 2026-11-22 用户裁决把它扩成**完整口径**：审批点搬到委派面（
// team_plan / team_dispatch 由 root 问人），执行面**零卡**：
//   - 授权面内 → 免审批放行（沙箱继续承担真实边界）；
//   - 范围外（声明效果/可写根/逃逸/AlwaysAsk）→ **拒绝**，不再落审批卡；
//   - 拒绝以 AccessRefusal 作为工具结果回给被委派者（结构化一句话），审批卡文案
//     只留在人类通道，绝不进入 worker/teammate 的上下文。
//
// 2026-12-07 用户裁决补上**父子封顶**（"子代理派发这个权限要看父亲是什么样的"）：
// 子代理的有效权限按父封顶——上限搬的是**父会话的权限档**（四模式 id），不是一对
// 旋钮；"子代理必须 0 卡，越权直接否决不用上报，派出的工单下面审批挡位直接干掉不用，
// 跟着权限档来"。因此：审批不再是独立旋钮（它取父档预设里的那一格，Judge 的 ask 由
// delegatedDenyAsk 折成 deny —— 边界是拒，不是弹卡），沙箱取"请求档 × 父档"更严者胜。
// 父是主会话 / Dot master 时上限是恒等（它按口径全权），父是 worker agent 时子上限
// 由继承的档一路传下去。
//
// 判定本身在 permission_judge.go（defaultpolicy.Judge + delegatedDenyAsk）；本文件
// 回答"这次调用是不是被委派面"、"封顶怎么套"（applyParentCap）与"拒绝长什么样"。

import (
	"context"
	"errors"
	"fmt"
	"strings"

	frameworktools "github.com/RedHuang-0622/Seele/tools"
	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	"github.com/RedHuang-0622/Seele/tools/permission/defaultpolicy"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// delegatedPlaneCtxKey 携带"本次调用属于被委派执行面"这一事实。
//
// 权限 v2 S3a 起它取代旧的员工主体 ctx（emp_<角色> + 逐格位）：主体层删除后仍必须
// 回答两件事——"这次调用是不是委派面"（零审批卡）与"派工单钉的沙箱档是什么"
// （readonly 员工不得写/执行）。两件都是**派发时的契约**，因此随 ctx 按构造传入，
// 不靠会话号反查。
type delegatedPlaneCtxKey struct{}

// delegatedPlane 是一次调用里已确定的委派面事实。
type delegatedPlane struct {
	// RoleName 只用于诊断/拒绝文案（不再参与判定）。
	RoleName string
	// Sandbox 是 mandate 的沙箱档：判定（Judge 的 Env）与工具面（Effect 允许表）
	// 读同一份值。空串 = 派工单未收窄（继承宿主默认：mandate 取 workspace_write，
	// 工具面不裁剪）。
	Sandbox defaultpolicy.SandboxMode
	// ParentCap 是**父会话的权限档**（四模式 id：confirm / auto_high / plan / full；
	// 见 ParentCapString / parentCapFromString）：空串 = 不设上限（父是主会话 /
	// Dot master 按口径全权时它读回来就是 full，上限是恒等）。
	//
	// 2026-12-07 用户裁决：子代理派发的权限按父封顶——"派出的工单下面**审批挡位直接
	// 干掉不用，跟着权限档来**"，因此这里搬的是**档**，不是一个审批旋钮。
	ParentCap string
}

// WithDelegatedExecution 把"这一轮是谁的派工单"放进 ctx：角色回合 / teammate 回合
// 在起手就知道了，无须下游按会话号反查（反查索引可能冷启动未命中）。
//
// toolsPolicy 用注册表里的派工口径（闭集见 NormalizeToolPolicy：readonly / readwrite /
// 空 = 未收窄；`full` 是"继承宿主默认"，与空同为未收窄）；readonly 折叠成 read_only
// 沙箱（不写盘、不执行命令），readwrite 折叠成 workspace_write。
//
// parentCap 是**父会话的权限档**（派发时算出，见 Router.parentDelegationCap；空串 =
// 不设上限）。上限不在这里预折：判定面（knobsFor）自己解 Mode → Preset 拿两格，
// 留痕面（DelegatedMandateAudit）自己算沙箱那一格——两边各算各的，一致性靠测试钉
// （用户裁决："解耦的东西直接不抽象出来一个共用函数"）。
func WithDelegatedExecution(ctx context.Context, roleName, toolsPolicy, parentCap string) context.Context {
	return context.WithValue(ctx, delegatedPlaneCtxKey{}, delegatedPlane{
		RoleName:  strings.TrimSpace(roleName),
		Sandbox:   delegatedSandboxFor(toolsPolicy),
		ParentCap: strings.TrimSpace(parentCap),
	})
}

// ParentCapString 把父会话的**权限档**编码成可搬运的串：四模式 id 原样（闭集是上游
// defaultpolicy.Mode，不自造档位名）。未识别的档不产出上限——调用方给不出一个档，
// 就没有"父档"这条事实。
func ParentCapString(mode defaultpolicy.Mode) string {
	if !mode.Valid() {
		return ""
	}
	return string(mode)
}

// parentCapFromString 解码上限为**父会话的权限档**；ok=false = 不设上限（空串）。
//
// 只认四模式 id（`defaultpolicy.ParseMode` 那一份闭集；旧档位名 manual/edit/auto
// 归 `MigrateLegacyTier` 管，不在这里收）。认不出的值**fail-closed 到 ModeConfirm**
// （最严的一档）：上限是被搬运的约束，把它读成"没有上限"等于让一次拼写错误静默放宽
// 子代理——与 NormalizeToolPolicy 的取向一致（绝不把未识别读成不收窄）。
func parentCapFromString(raw string) (defaultpolicy.Mode, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	mode, err := defaultpolicy.ParseMode(trimmed)
	if err != nil {
		return defaultpolicy.ModeConfirm, true
	}
	return mode, true
}

// stricterSandbox 回答两档沙箱**哪一档更严**（"更严者胜"）。
//
// 序不是这里自造的：`SandboxMode.Effects` 就是权限 v2 唯一的效果允许集，
// read_only ⊂ workspace_write ⊂ full_access，因此"效果集是子集"即"更严"。未知档
// （Effects 返回 0）按最严处理（空集 ⊆ 任何集合），绝不把未知读成"更宽"。
func stricterSandbox(a, b defaultpolicy.SandboxMode) defaultpolicy.SandboxMode {
	effectsA, effectsB := a.Effects(false), b.Effects(false)
	if effectsA&^effectsB == 0 {
		return a
	}
	return b
}

// applyParentCap 把父会话的**权限档**套到请求沙箱上：**更严者胜**（子不得被抬得比
// 父高）。只返回沙箱那一格——审批不是旋钮，它跟着父档的预设走（见 knobsFor）。
//
// 上限只在 判定面（knobsFor，自己解档）/ 留痕面（DelegatedMandateAudit）/
// 工具面（ToolFaceForContext） 三处各自应用，不合并成一个共用函数：一致性靠
// permission_judge_test 钉住。
func applyParentCap(sandbox defaultpolicy.SandboxMode, parentCap string) defaultpolicy.SandboxMode {
	mode, ok := parentCapFromString(parentCap)
	if !ok {
		return sandbox
	}
	preset, err := defaultpolicy.PresetFor(mode)
	if err != nil {
		// ParseMode 已归一到闭集，这里防御性地落到最保守的一档（与 knobsFor 的非
		// 委派分支同一处置）。
		return stricterSandbox(sandbox, defaultpolicy.SandboxReadOnly)
	}
	return stricterSandbox(sandbox, preset.Sandbox)
}

// delegatedMandateFor 回答**留痕面/工具面**读的那个沙箱档：派工单钉的沙箱档 ×
// 父档上限。
//
// requestedSandbox 传 "" = 派工单未收窄（mandate 取缺省 workspace_write，与
// delegatedSandboxFor 的 "" 语义逐字同义）。
func delegatedMandateFor(requestedSandbox defaultpolicy.SandboxMode, parentCap string) defaultpolicy.SandboxMode {
	sandbox := requestedSandbox
	if sandbox == "" {
		sandbox = defaultpolicy.SandboxWorkspaceWrite
	}
	return applyParentCap(sandbox, parentCap)
}

// delegatedMandate 是 delegatedMandateFor 的派工单口径入口（口径 → 沙箱档 → 上限）。
func delegatedMandate(toolsPolicy, parentCap string) defaultpolicy.SandboxMode {
	return delegatedMandateFor(delegatedSandboxFor(toolsPolicy), parentCap)
}

// NormalizeToolPolicy 是**派发期工具策略闭集**的唯一归一处（AGENTS §8.3：一份判据 =
// 一处函数）。派工单只接受三值：
//
//	""         派工单没指定这一档（交给子会话自己的缺省 readonly）
//	readonly   → delegatedSandboxFor 折成 read_only（不写盘、不执行命令）
//	readwrite  → delegatedSandboxFor 折成 workspace_write（沙箱内读/写/执行）
//
// 其余（含 `full`——它是"继承宿主默认"，不是可分配口径）显式报错，错误文案带上被拒
// 的原值。归一 = 去空白 + 小写折叠（`"  ReadOnly "` → `readonly`）：方向是**收紧**，
// 折进闭集就按那一档判，折不进才拒——绝不把"未识别"读成"不收窄"。
//
// 判据有两处使用，读的都是这一份：session_spawn 的派发前校验（scopedSessionSpawn）、
// 以及 delegatedSandboxFor 的归一侧；写入侧（teammate spec / `--tools-policy`）同样
// 只读这一份。
func NormalizeToolPolicy(raw string) (string, error) {
	switch value := strings.ToLower(strings.TrimSpace(raw)); value {
	case dto.ToolPolicyInherit:
		return dto.ToolPolicyInherit, nil
	case dto.ToolPolicyReadonly:
		return dto.ToolPolicyReadonly, nil
	case dto.ToolPolicyReadWrite:
		return dto.ToolPolicyReadWrite, nil
	default:
		return "", fmt.Errorf(
			"工具策略 %q 非法：只接受 %s|%s（空 = 交给子会话默认 %s；%s 属于继承宿主，不是可分配口径）",
			raw, dto.ToolPolicyReadonly, dto.ToolPolicyReadWrite, dto.ToolPolicyReadonly, dto.ToolPolicyFull)
	}
}

// delegatedSandboxFor 是"派工口径 → mandate 沙箱档"的唯一映射；可接受集与归一读
// NormalizeToolPolicy 那一份（不另写第二份闭集）：
//
//	readonly   → read_only        不写盘、不执行命令（只允许 FSRead）
//	readwrite  → workspace_write  沙箱内读/写/执行
//	其余（空 / 闭集之外）→ ""（继承宿主默认）
//
// "" 不是一种沙箱，而是"派工单没有收窄"：判定的 mandate 仍取 workspace_write
// （沙箱内全权），工具面也不按 Effect 裁剪——与旧口径里"继承档按宿主默认判、
// 工具面不收窄"逐字同义。
//
// 闭集之外的未知值（例如 `full`）在**派发期**就被 NormalizeToolPolicy 挡掉了
// （session_spawn 的派发前校验）；这里落到 "" 只是防御——它读的是同一份闭集，
// 不会把"未知值"读成另一档收窄。
func delegatedSandboxFor(toolsPolicy string) defaultpolicy.SandboxMode {
	normalized, err := NormalizeToolPolicy(toolsPolicy)
	if err != nil {
		return ""
	}
	switch normalized {
	case dto.ToolPolicyReadonly:
		return defaultpolicy.SandboxReadOnly
	case dto.ToolPolicyReadWrite:
		return defaultpolicy.SandboxWorkspaceWrite
	default:
		return ""
	}
}

// DelegatedMandateAudit 返回一次委派面的审计读数：**沙箱那一格**（`mandate_sandbox`），
// 给要把"这一轮按什么判"写进事实的地方用（会话首事件的无头放行留痕）。
//
// 只报一格是裁决的直接后果："派出的工单下面**审批挡位直接干掉不用，跟着权限档来**"
// —— 留痕里不再有 `approval_policy` 这一格（它是旧的两旋钮口径留下的）。
//
// 它自己算（delegatedMandate），判定面自己算（knobsFor 解 Mode → Preset 拿两格）：
// 两边**不共用函数**（用户裁决："解耦的东西直接不抽象出来一个共用函数"），
// 一致性靠 permission_judge_test 钉（TestDelegatedPlaneMandateKnobsComeFromDispatchOrder
// 与 TestDelegatedPlaneParentCapClampsMandate 都断言"留痕的沙箱 == 判定读到的沙箱"）。
//
// parentCap 是父会话的权限档（空串 = 不设上限）；报的是**封顶之后**的沙箱档。
func DelegatedMandateAudit(toolsPolicy, parentCap string) string {
	return string(delegatedMandate(toolsPolicy, parentCap))
}

// delegatedPlaneFromContext 取 ctx 里的委派面事实（没有 → 不是委派面）。
func delegatedPlaneFromContext(ctx context.Context) (delegatedPlane, bool) {
	if ctx == nil {
		return delegatedPlane{}, false
	}
	plane, ok := ctx.Value(delegatedPlaneCtxKey{}).(delegatedPlane)
	return plane, ok
}

// parentDelegationCap 回答"这次派发的**父**是谁 → 子代理的权限上限是什么"（父会话的
// 权限档，四模式 id；空串 = 不设上限）。
//
// 父是谁只由一个既有判据回答，不写角色名字符串比较：`delegatedExecutionPlane` /
// ctx 里的 delegatedPlane（权限 v2 的"这次调用是不是落在被委派面"单点判据，见
// permission_worker_gate.go）。它正好把用户裁决的两支分开：
//
//   - 父**不是**被委派面 = 主会话 / Dot master（root 主体，有人类可问，见
//     MasterTurnRunner 只带能力轴、不写 delegatedPlane）：父档 = 它自己的权限模式，
//     读 `PermissionGate.modeFor` 那一份唯一读面（夹着旧的 full_access 配置开关与
//     会话级选择）。主会话按口径是全权（full → full_access × never），此时上限是
//     **恒等**——"不设上限"落地成什么都不收窄，常规路径逐字不变。
//   - 父**是**被委派面 = worker agent 在派下一层：被委派面**没有独立的权限档**，
//     它手上唯一的档事实就是它自己收到的那条上限（祖父的档传下来那一条）。因此这里
//     原样再往下传：有上限就同一条上限，没有就继续不设上限——"孙 ≤ 子 ≤ 父"这条链
//     靠继承自洽，不在这里把父的派工单沙箱反推成一个档（那需要自造一张映射表）。
//     注：今天的角色装配表不给 worker 注册 session_spawn（boot/shared/role_assembly.go
//     的 subsession 表没有 RegisterChildSessionTools），这一支是防万一。
//
// 读面未装配（Deps.ParentPermissionMode == nil，测试桩 / 纯管家组合根）或模式未解析
// 出来（!Mode.Valid()）→ 空串 = 不设上限：没有事实时**不猜**一个上限出来，这与
// `delegatedSandboxFor` 对未知值退成 ""（不收窄）同一取向，且与裁决落地前的行为
// 逐字一致。
func (r *Router) parentDelegationCap(ctx context.Context) string {
	if r == nil {
		return ""
	}
	if plane, ok := delegatedPlaneFromContext(ctx); ok {
		return plane.ParentCap
	}
	if r.deps.ParentPermissionMode == nil {
		return ""
	}
	return ParentCapString(r.deps.ParentPermissionMode(ctx))
}

// delegatedExecutionPlane 报告本次调用是否落在**被委派执行面**上：
//
//   - ctx 里有派工单（角色回合 / teammate 回合按构造用 WithDelegatedExecution 写入，
//     含 ToolsPolicy 为空/full 的"继承宿主默认"档）；
//   - 子代理（SceneScope 的 Role=subagent 且带节点/场景 ID）。
//
// 主代理 / Dot master 两样都没有，是唯一**有人类可问**的调用面（委派点的 ask 与
// root 自身的规则 ask 都落在它身上）。这是"审批点只在委派面"的判据单点。
func delegatedExecutionPlane(ctx context.Context) bool {
	if _, ok := delegatedPlaneFromContext(ctx); ok {
		return true
	}
	scope := dto.SceneScopeFromContextOrEmpty(ctx)
	return scope.SceneID != "" && scope.Role == dto.RoleSubAgent
}

// permissionPlaneSubject 是框架侧的**粗粒度** engine id：主代理面 = root，被委派面 =
// 派工单里的角色名（没有名字时退成 "delegated"）。权限 v2 不按主体判定（判定只吃
// 声明 + 两旋钮），这个 id 只保留给框架的审批归属、拒绝文案与控制类语义；它刻意
// 不携带"员工权限账本"（那层已删除）。
func permissionPlaneSubject(ctx context.Context, delegated bool) toolspermission.Subject {
	if !delegated {
		return toolspermission.Subject(toolspermission.SubjectRoot)
	}
	if plane, ok := delegatedPlaneFromContext(ctx); ok && plane.RoleName != "" {
		return toolspermission.Subject(plane.RoleName)
	}
	return toolspermission.Subject("delegated")
}

// AccessRefusal 是**被委派执行面**的结构化拒绝：它作为工具结果回给 worker /
// teammate / subagent，说明"哪一把工具、以什么执行面、被哪条边界拒绝"，并明确
// **不转入人工审批**。它 Unwrap 到原始权限错误，因此 errors.Is(ErrPermissionDenied
// / ErrToolNotVisible) 与工具记录的权限归类都不变。
type AccessRefusal struct {
	Tool    string
	Subject string
	// Reason 是稳定的小写原因码（not_in_execution_face / outside_grant）。
	Reason string
	Cause  error
}

// AccessRefusalReasonNotInExecutionFace 表示工具不在该执行面（未声明/沙箱不允许）。
const AccessRefusalReasonNotInExecutionFace = "not_in_execution_face"

// AccessRefusalReasonOutsideGrant 表示这一族能力被 mandate 收窄或在可写根之外。
const AccessRefusalReasonOutsideGrant = "outside_grant"

// Error 是回给被委派者的**一行**结构化结论：不带审批卡文案、不带人类选项。
func (refusal *AccessRefusal) Error() string {
	if refusal == nil {
		return "permission denied (delegated execution)"
	}
	cause := ""
	if refusal.Cause != nil {
		cause = refusal.Cause.Error()
	}
	return fmt.Sprintf("permission denied (delegated execution): tool %q is outside the grant for subject %q (reason %s); refused inside the sandbox boundary, no human approval requested: %s",
		refusal.Tool, refusal.Subject, refusal.Reason, cause)
}

// Unwrap 让 errors.Is 仍能命中框架的 ErrPermissionDenied / ErrToolNotVisible。
func (refusal *AccessRefusal) Unwrap() error {
	if refusal == nil {
		return nil
	}
	return refusal.Cause
}

// refusalForDelegatedPlane 把权限门返回的错误在**被委派执行面**上折成结构化拒绝；
// 其它错误（工具自身失败、root 侧的错误）原样透传。
func refusalForDelegatedPlane(delegated bool, subject toolspermission.Subject, tool string, err error) error {
	if !delegated || err == nil {
		return err
	}
	reason := AccessRefusalReasonOutsideGrant
	switch {
	case errors.Is(err, frameworktools.ErrToolNotVisible):
		reason = AccessRefusalReasonNotInExecutionFace
	case errors.Is(err, frameworktools.ErrPermissionDenied):
	default:
		return err
	}
	return &AccessRefusal{
		Tool:    tool,
		Subject: string(subject),
		Reason:  reason,
		Cause:   err,
	}
}

// workerVerdict / delegatedMandateVerdict 随位运算层在权限 v2 S3a 删除：两者唯一的
// 调用方是已退役的 Enforce（`gate()` 早已把 Enforcer 置 nil），判据读的是
// cfg.Subjects 的位覆盖与 mandate 组名单——两条都属本层删除面。被委派面的判定现在是
// `permission_judge.go` 的 delegatedDenyAsk（mandate = Sandbox × Approval 两旋钮）。
