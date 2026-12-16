package registry

// Deprecated: 判定已切到 defaultpolicy（权限 v2 S2）；S3a 已删除主体层 / 位运算 /
// 向量层在本文件的参与面，S3b 已删除规则表、档位向量与 Checker 壳。

// permission_policy.go —— 权限**执行门**（PermissionGate）在判定之外的两个读面：
// 配置快照与被委派执行面的工具面。
//
// 历史：2026-10-16 M2-C4 后这个文件只留带状态的执行面（纯判据与词表归位到
// backend/limit/policy）。权限 v2 S3a（2026-11-22）删掉了其中的主体解析
// （classFor / roleSessionClass / resolveEmployeeSubject / emp_<角色> 主体）、
// 逐格授权（EmployeePermission 家族）与向量读面（callVector / employeeVector）：
// 判定只吃工具声明 + 两旋钮（defaultpolicy.Judge），工具面只读声明与 mandate 沙箱。

import (
	"context"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
)

// configSnapshot 取当前权限配置快照（判定只读其中的 Mode）。
func (state *PermissionGate) configSnapshot() toolspermission.PermissionConfig {
	state.mu.RLock()
	defer state.mu.RUnlock()
	return state.cfg
}

// ToolFaceForContext 回答"本次调用的执行面是否允许这个工具的声明副作用"。
//
// 权限 v2 S3a 起判据只有两份输入：**工具声明**（Decl.Effect）与**mandate 沙箱档**
// （ctx 里的 delegatedPlane，派发时按 ToolsPolicy 钉死）。它与 Judge 的
// `Sandbox.Allows(decl.Effect)` 是同一条判据，因此"列出来但一调就拒"不会出现在
// 声明层面（路径越界/危险命令仍由 Judge 在调用期判，那属于目标而不是能力）。
//
// 沙箱档读的是 delegatedMandateFor —— **父会话的权限档**（delegatedPlane.ParentCap）
// 一并生效：父档收窄了子，工具面也收窄同一档，否则"判定按 read_only、工具面按
// workspace_write"会把写工具摆进子的工具面再一调就拒。
//
// 未被委派的 ctx（主代理 / Dot master / 普通子代理）与"派工单未收窄且没有父上限"
// （继承宿主默认）一律返回 true：它们的可见性由 tools.Policy 的节点作用域、目标面
// 与插件面决定，本方法不新增限制。
func (state *PermissionGate) ToolFaceForContext(ctx context.Context, toolName string) bool {
	if state == nil {
		return true
	}
	plane, ok := delegatedPlaneFromContext(ctx)
	if !ok || (plane.Sandbox == "" && plane.ParentCap == "") {
		return true
	}
	decl, declared := state.declLookup(toolName)
	if !declared {
		// 未声明 = Judge 也会 deny（fail-closed）：不摆进被委派者的工具面。
		return false
	}
	sandbox := delegatedMandateFor(plane.Sandbox, plane.ParentCap)
	return sandbox.Allows(decl.Effect, false)
}
