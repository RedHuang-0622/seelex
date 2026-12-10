package registry

// 权限 v2（S3a）现状：本文件只剩 `delegatedExecutionPlane` / `AccessRefusal` /
// `refusalForDelegatedPlane` 三个**在用**符号（Middleware 的入口判定与拒绝落点）。
// 位运算层的 `workerVerdict` / `delegatedMandateVerdict` / `delegatedAuthoredCells`
// 已随退役的 `Enforce` 删除——被委派面的判据是 mandate + `delegatedDenyAsk`
// （permission_judge.go）。

// permission_worker_gate.go —— **被委派执行面**（worker / teammate / subagent）的
// 裁决落点：免人类审批、越界即结构化拒绝。
//
// 2026-11-21 用户拍板：workeragent / teammate agent / 传统 subagent 的运行不应有
// 审批判定——审批卡要么污染上下文、要么阻塞任务回合；边界由 git worktree + agent
// 沙盒承担。
//
// 2026-11-22 用户裁决把它扩成**完整口径**：审批点搬到委派面（subagents_dispatch /
// team_plan / team_dispatch 由 root 问人），执行面**零卡**：
//   - 授权面内 → 免审批放行（沙箱继续承担真实边界）；
//   - 范围外（声明效果/可写根/逃逸/AlwaysAsk）→ **拒绝**，不再落审批卡；
//   - 拒绝以 AccessRefusal 作为工具结果回给被委派者（结构化一句话），审批卡文案
//     只留在人类通道，绝不进入 worker/teammate 的上下文。
//
// 判定本身在 permission_judge.go（defaultpolicy.Judge + delegatedDenyAsk）；本文件
// 只回答"这次调用是不是被委派面"以及"拒绝长什么样"。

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
}

// WithDelegatedExecution 把"这一轮是谁的派工单"放进 ctx：角色回合 / teammate 回合
// 在起手就知道了，无须下游按会话号反查（反查索引可能冷启动未命中）。
//
// toolsPolicy 用注册表里的派工口径（readonly / readwrite / full|空=继承宿主默认）；
// readonly 折叠成 read_only 沙箱（不写盘、不执行命令），其余折叠成 workspace_write。
func WithDelegatedExecution(ctx context.Context, roleName, toolsPolicy string) context.Context {
	return context.WithValue(ctx, delegatedPlaneCtxKey{}, delegatedPlane{
		RoleName: strings.TrimSpace(roleName),
		Sandbox:  delegatedSandboxFor(toolsPolicy),
	})
}

// delegatedSandboxFor 是"旧派工口径 → mandate 沙箱档"的唯一映射。
//
//	readonly   → read_only        不写盘、不执行命令（只允许 FSRead）
//	readwrite  → workspace_write  沙箱内读/写/执行
//	其余（空 / full / 未识别）→ ""（继承宿主默认）
//
// "" 不是一种沙箱，而是"派工单没有收窄"：判定的 mandate 仍取 workspace_write
// （沙箱内全权），工具面也不按 Effect 裁剪——与旧口径里"继承档按宿主默认判、
// 工具面不收窄"逐字同义。写入侧 ValidToolPolicy 已挡掉未知值，这里只是防御。
func delegatedSandboxFor(toolsPolicy string) defaultpolicy.SandboxMode {
	switch strings.ToLower(strings.TrimSpace(toolsPolicy)) {
	case dto.ToolPolicyReadonly:
		return defaultpolicy.SandboxReadOnly
	case dto.ToolPolicyReadWrite:
		return defaultpolicy.SandboxWorkspaceWrite
	default:
		return ""
	}
}

// delegatedPlaneFromContext 取 ctx 里的委派面事实（没有 → 不是委派面）。
func delegatedPlaneFromContext(ctx context.Context) (delegatedPlane, bool) {
	if ctx == nil {
		return delegatedPlane{}, false
	}
	plane, ok := ctx.Value(delegatedPlaneCtxKey{}).(delegatedPlane)
	return plane, ok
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
