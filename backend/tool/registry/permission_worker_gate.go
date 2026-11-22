package registry

// 权限 v2（S2）现状：`delegatedExecutionPlane` / `AccessRefusal` /
// `refusalForDelegatedPlane` 仍是**在用**的（Middleware 与拒绝落点）；
// `workerVerdict` / `delegatedMandateVerdict` / `delegatedAuthoredCells` 只被已退役的
// `Enforce` 调用——S2 起被委派面的判据是 mandate + `delegatedDenyAsk`
// （permission_judge.go），这三个函数随旧层在 S3 删除。

// permission_worker_gate.go —— **被委派执行面**（worker / teammate / subagent）的
// 裁决落点：免人类审批、越界即结构化拒绝。
//
// 2026-11-21 用户拍板：workeragent / teammate agent / 传统 subagent 的运行不应有
// 审批判定——审批卡要么污染上下文、要么阻塞任务回合；边界由 git worktree + agent
// 沙盒承担。
//
// 2026-11-22 用户裁决把它扩成**完整口径**：审批点搬到委派面（fork_subagents /
// team_plan / team_dispatch 由 root 问人），执行面**零卡**：
//   - 授权面内 → 免审批放行（沙箱继续承担真实边界）；
//   - 范围外（显式 `!tag` / 主体平面没给的族 / 断位）→ **拒绝**，不再落审批卡；
//   - 拒绝以 AccessRefusal 作为工具结果回给被委派者（结构化一句话），审批卡文案
//     只留在人类通道，绝不进入 worker/teammate 的上下文。
//
// 范围外的判据有两条（都收在本文件）：
//   - 员工档（emp_ro / emp_rw）→ workerVerdict：主体授权平面给位就放行，否则拒绝；
//   - 继承宿主默认档（ToolsPolicy 空 / full，主体类落成 root）→
//     delegatedMandateVerdict：宿主档位不是派发给它的授权，按
//     policy.DelegatedMandateAllows 的默认 mandate（沙箱内允许 ro / rw / bash /
//     sched；ctl / adm / rw_desktop 不给）判，显式授予优先、显式 `!tag` 不翻案。
//
// 为什么单独成文件：Enforce（permission_enforce.go）已到文件预算（contract 的
// TestBM001FileSizeBudget，「要长大先拆」），而这一组判据是独立的裁决面——只消费
// 配置主体授权平面与调用身份，不碰 Enforce 的向量/规则状态。

import (
	"context"
	"errors"
	"fmt"

	frameworktools "github.com/RedHuang-0622/Seele/tools"
	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	"github.com/RedHuang-0622/seelex/backend/limit/policy"
)

// delegatedExecutionPlane 报告本次调用是否落在**被委派执行面**上：
//
//   - 子代理（sub 主体类）；
//   - 员工主体类（emp_ro / emp_rw）——老调用面只带主体类、不带员工身份；
//   - 带员工身份的执行面（teammate / worker，含 ToolsPolicy 为空/full 的"继承宿主
//     默认"档——它们的 class 会落成 root，但 ctx 里的员工身份仍在）。
//
// 主代理 / Dot master 没有员工身份、class 也是 root，是唯一**有人类可问**的调用面
// （委派点的 ask 与 root 自身的规则 ask 都落在它身上）。这是"审批点只在委派面"
// 的判据单点。
func delegatedExecutionPlane(ctx context.Context, class policy.SubjectClass) bool {
	switch class {
	case policy.SubjectClassSub, policy.SubjectClassEmployeeRO, policy.SubjectClassEmployeeRW:
		return true
	}
	_, ok := employeeFromContext(ctx)
	return ok
}

// AccessRefusal 是**被委派执行面**的结构化拒绝：它作为工具结果回给 worker /
// teammate / subagent，说明"哪一把工具、以什么主体、被哪条边界拒绝"，并明确
// **不转入人工审批**。它 Unwrap 到原始权限错误，因此 errors.Is(ErrPermissionDenied
// / ErrToolNotVisible) 与工具记录的权限归类都不变。
type AccessRefusal struct {
	Tool    string
	Subject string
	Class   policy.SubjectClass
	// Reason 是稳定的小写原因码（not_in_execution_face / outside_grant）。
	Reason string
	Cause  error
}

// AccessRefusalReasonNotInExecutionFace 表示工具不在该主体的执行面（断位/不可路由）。
const AccessRefusalReasonNotInExecutionFace = "not_in_execution_face"

// AccessRefusalReasonOutsideGrant 表示这一族能力被显式收窄或未获授权。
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
	return fmt.Sprintf("permission denied (delegated execution): tool %q is outside the grant for subject %q (class %s, reason %s); refused inside the sandbox boundary, no human approval requested: %s",
		refusal.Tool, refusal.Subject, refusal.Class, refusal.Reason, cause)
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
func refusalForDelegatedPlane(delegated bool, subject toolspermission.Subject, class policy.SubjectClass, tool string, err error) error {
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
		Class:   class,
		Reason:  reason,
		Cause:   err,
	}
}

// workerVerdict 是 worker/teammate（员工档）向量**沉默**组的裁决。
//
// 判据只有一条：**主体授权平面**（cfg.Subjects 里这个主体类的行）给足了这一组的
// 位 → 免审批放行；平面没给 → **拒绝**（2026-11-22 起不再落执行选择页面：执行面
// 没有人类在环，卡只会污染上下文或阻塞回合）。边界仍由 git worktree + agent 沙盒
// （ExecutionGateway / SandboxRunner / ProjectScope）在放行之后承担。
//
// 两个刻意不并（AGENTS.md §8.2"像却不并"）：
//   - 与 ToolFaceForSubject 的位读法同形，但主体条目缺失的语义相反——工具面是
//     "面上没条目就不收窄"（宽松），这里是"平面上没条目就不放行"（收紧）；
//   - 与主体位覆盖的三态读法同源，但那条契约要区分"判过/没判过"，这里只要
//     二值裁决。
func (state *PermissionGate) workerVerdict(cfg toolspermission.PermissionConfig, class policy.SubjectClass, group toolspermission.PermissionGroup) (toolspermission.Action, bool) {
	if class != policy.SubjectClassEmployeeRO && class != policy.SubjectClassEmployeeRW {
		return toolspermission.ActionDeny, true
	}
	if group.Name != "" {
		if grant, ok := cfg.Subjects[policy.SubjectForClass(class)]; ok && policy.GrantCoversGroup(grant, group) {
			return toolspermission.ActionAllow, true
		}
	}
	return toolspermission.ActionDeny, true
}

// delegatedMandateVerdict 是**继承宿主默认**（ToolsPolicy 空 / full）的被委派
// 执行面的裁决落点：主体类落成 root，但调用面不是主代理——宿主的会话档位是主代理
// 自己的选择，不是派发给它的授权。
//
// 判据顺序（权限 v2 S3a 删掉向量层之后，只剩三条）：
//
//  1. 显式 deny 规则（危险命令）→ 拒绝，mandate 不越过它；
//  2. 沉默 → mandate 地板（policy.DelegatedMandateAllows）：沙箱内的写/执行面放行，
//     ctl / adm / rw_desktop 拒绝；
//  3. 其余（未分封、mandate 之外的组）→ 拒绝。
//
// 为什么不落回框架：这里的 subject 仍是 root（继承档按宿主身份判），框架的 root
// 主体条目含 ctl / adm / rw_desktop，落回它等于把主代理的能力面借给被委派者——
// 那正是本批要关掉的越权通路。执行面没有人类可问，因此也不返回 ActionAsk。
func (state *PermissionGate) delegatedMandateVerdict(
	ctx context.Context,
	cfg toolspermission.PermissionConfig,
	class policy.SubjectClass,
	subject toolspermission.Subject,
	name string,
	meta frameworktools.ToolMeta,
	argsJSON string,
) (toolspermission.Action, bool) {
	// 1) 危险命令：显式 deny 规则最硬，先判（沙箱之前就拦）。
	if result, _ := state.decideFor(subject, name, meta, argsJSON); result == toolspermission.ResultDeny {
		return toolspermission.ActionDeny, true
	}
	group, routed := policy.RoutePermissionGroup(cfg.Groups, name)
	if !routed {
		// 未分封 / 不可路由：执行面直接拒绝（不落回宿主 root 平面）。
		return toolspermission.ActionDeny, true
	}
	// 2) 沉默 → 默认 mandate 地板（沙箱内全权）。
	if policy.DelegatedMandateAllows(class, group.Name) {
		return toolspermission.ActionAllow, true
	}
	// 3) mandate 之外的族（ctl / adm / rw_desktop）：拒绝且零审批卡。
	return toolspermission.ActionDeny, true
}
