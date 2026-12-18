package assemble

import (
	"context"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	"github.com/RedHuang-0622/Seele/tools/permission/defaultpolicy"

	"github.com/RedHuang-0622/seelex/contract/dto"
	seetelemetry "github.com/RedHuang-0622/seelex/internal/telemetry"
)

// SetPermissionConfig 安装权限门控：Mode + Groups + Subjects + Rules + ApprovalHandler。
// 门控作为 tools.Registry middleware 在每次工具调度前生效。
func (r *Runtime) SetPermissionConfig(cfg toolspermission.PermissionConfig, handler toolspermission.ApprovalHandler) {
	if r.permission != nil {
		r.permission.Set(cfg, handler)
	}
}

// SetRolePermissionVectorResolver 已随权限向量层在 S3a 删除：判定不再消费
// "生效向量"（见 backend/tool/registry/permission_judge.go 的两旋钮）。向量的
// 持久化与展示面（会话级角色登记、设置面板）仍在 application/policy。

// SetRoleSessionOwnerResolver 已随权限 v2 S3b 删除：被委派面（含角色会话）零人类
// 审批，主代理面的审批会话就是调用会话原值，不再需要"角色会话 → 宿主主会话"的
// 呈现归属折算。持久化/展示面属 S3c 的角色权限面板链。

// FullAccess 报告进程级是否处于全权模式（装配/诊断面）。
func (r *Runtime) FullAccess() bool {
	return r.permission != nil && r.permission.FullAccess()
}

// SetFullAccess 设置进程级全权模式。
func (r *Runtime) SetFullAccess(on bool) {
	if r.permission != nil {
		r.permission.SetFullAccess(on)
	}
}

// SetFullAccessFor 按会话设置全权模式（G4 归属面）：执行门的全权短路按
// 工具调度 ctx 的会话解析，A 会话的决定不替 B 会话放行。
func (r *Runtime) SetFullAccessFor(sessionID string, on bool) {
	if r.permission != nil {
		r.permission.SetFullAccessFor(sessionID, on)
	}
}

// FullAccessFor 返回指定会话生效的全权模式（探针/诊断面；与 middleware
// 同源解析）。
func (r *Runtime) FullAccessFor(sessionID string) bool {
	return r.permission != nil && r.permission.FullAccessFor(sessionID)
}

// PermissionProfile 返回进程级默认权限模式（装配/诊断面）。
func (r *Runtime) PermissionProfile() string {
	if r.permission == nil {
		return string(dto.PermissionProfileConfirm)
	}
	return r.permission.PermissionProfile()
}

// SetPermissionProfileFor 按会话设置权限模式（G4 归属面）：执行门按工具调度 ctx
// 的会话解析模式，A 会话的切换不替 B 会话放行。只接受四模式 id。
func (r *Runtime) SetPermissionProfileFor(sessionID, profile string) error {
	if r.permission == nil {
		return nil
	}
	return r.permission.SetPermissionProfileFor(sessionID, profile)
}

// SetAllowDesktopFor 按会话设置「允许操作电脑」开关（默认 false）。它不是第五个
// 模式：关掉时判定层在 Judge 之外直接拒绝 Desktop 效果的调用。
func (r *Runtime) SetAllowDesktopFor(sessionID string, allow bool) {
	if r.permission == nil {
		return
	}
	r.permission.SetAllowDesktopFor(sessionID, allow)
}

// SetAllowNetFor 按会话设置「允许联网」开关（默认 false）。它不是第五个模式：只决定
// workspace_write 档的沙箱效果表是否含 Net（上游 defaultpolicy 是唯一效果表）。
func (r *Runtime) SetAllowNetFor(sessionID string, allow bool) {
	if r.permission == nil {
		return
	}
	r.permission.SetAllowNetFor(sessionID, allow)
}

// delegationParentMode 是父子封顶（2026-12-07 用户裁决）的父档读面：派发时读
// **父会话自己的**权限模式，作为子代理的权限上限。读的是权限门的 modeFor 那一份
// （唯一模式读面，含旧的 full_access 配置开关与会话级选择）——父按什么判，上限
// 就是什么，不另算一份。
//
// 权限门未装配（纯内核装配 / 测试桩）→ 返回 ""（!Valid()）= 不设上限。
func (r *Runtime) delegationParentMode(ctx context.Context) defaultpolicy.Mode {
	if r == nil || r.permission == nil {
		return ""
	}
	return r.permission.DelegationParentMode(seetelemetry.SessionIDFromContext(ctx))
}
