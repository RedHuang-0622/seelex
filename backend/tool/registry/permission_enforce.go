package registry

// Deprecated: 判定已切到 defaultpolicy（权限 v2 S2；S3 删除本层的判定参与面）。

// permission_enforce.go —— 框架权限位挂载点（BitEnforcer）与**委派面 ask-first** 裁决。
//
// 2026-11-22 用户裁决（逐字）：**审批点从"执行面"搬到"委派面"**。
//
//	用户在 teamwork 之于 teammate，子代理派发之于 subagent，worker 之于 master，
//	都是 ask first。对于 subagent、teammate、worker agent 处理的任务内容，要么是
//	mainagent 或者 master agent 代劳处理权限相关的内容且处理不进上下文，要么就是
//	给我搞好沙箱然后在沙箱里面全权做。
//
// 因此本文件有两条**新裁决**（其余判据与搬出前逐条一致）：
//
//  1. **委派面 ask first**：root 调用 fork_subagents / team_plan / team_dispatch 时
//     返回 ActionAsk——人类确认的是"要不要派"这一步，**任何档位（含 full）都不例外**
//     （full 是对执行面的授权，不是对"再派一个 agent"的授权）。名单的唯一事实是
//     policy.DelegationAskTools（规则表由它派生，这里只读它）。
//  2. **执行面零人类审批**：被委派执行面（sub / emp_*，含"继承宿主默认"的员工）在
//     授权范围之外**直接拒绝**（ActionDeny），绝不返回 ActionAsk 去开一张卡。拒绝
//     的结构化理由由 Middleware 落成 AccessRefusal（见 permission_worker_gate.go）。
//
// 在此之上的第三条（2026-11-22 缺口补齐）：**继承档的 mandate 地板**。主体类落成
// root 的 teammate / worker（ToolsPolicy 空 / full）不再按宿主会话档位展开——那是
// 主代理自己的选择，不是派发给它的授权。改由 policy.DelegatedMandateAllows 判定
// （沙箱内允许 ro / rw / bash / sched；ctl / adm / rw_desktop 不给），显式
// 授予优先、显式 `!tag` 不翻案。判据落在 permission_worker_gate.go 的
// delegatedMandateVerdict（本文件只挑路，且必须放在 FullAccessFor 之前）。
//
// 判据顺序（唯一一条，三态，见 policy.PermissionVectorCells）：
//
//	1. 显式 deny 规则永远硬（危险命令）→ 直接拒绝，任何主体、任何档位都不例外；
//	2. 显式 `!tag` / 断位（向量里没有这一族）→ 被委派执行面拒绝、root 交回框架
//	   （规则层的 ask 照旧说话；root 是唯一有"人"可问的调用面）；
//	3. 已授权 → 员工/子代理直接放行（赋权即免审批，边界由 git worktree + agent
//	   沙盒承担）；root 在其档位不是 full 时同样免审批。
//
// 向量从哪来（permission_policy.go 的 callVector）：root = 会话档位的预设
// （policy.TierVector）；员工 = (会话, 角色) 的生效向量（登记优先、缺失走四级链路；
// 读面没接上时按 ctx 身份自带的格子/档位派生）。显式分配与运行时派生都不写共享
// 主体表（旧的第二条判据已收掉）。

import (
	"context"

	frameworktools "github.com/RedHuang-0622/Seele/tools"
	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	"github.com/RedHuang-0622/seelex/backend/limit/policy"
)

// Enforce 实现框架 permission.BitEnforcer：在**位/组/规则之前**用权限向量接管判定。
func (state *PermissionGate) Enforce(ctx context.Context, subject toolspermission.Subject, meta frameworktools.ToolMeta, name, argsJSON string) (toolspermission.Action, bool) {
	class := state.classFor(ctx)
	cfg := state.configSnapshot()
	delegated := delegatedExecutionPlane(ctx, class)
	// 1) 委派面 ask first：人类确认发生在"要不要派"这一步（含 full **档位**）。
	//    被委派者自己再想派生一层（teammate 调 team_dispatch 等）没有人类可问，
	//    直接拒绝——不把"派的授权"二次转授出去。
	//
	//    例外只有两种，都是"权限系统没装配"的现场：配置 Mode=full_access（不是 GUI
	//    的 full 档位）表示"整套权限系统关闭"；或根本没有分组/主体表（零值配置 /
	//    纯测试装配）——此时没有规则层也没有审批处理器，委派点无从问人。GUI/CLI 的
	//    full 档位仍走这段 ask（见 PermissionTierFull）；规则-only 的老配置由框架
	//    规则层（MergePermissionConfig 强制追加的委派 ask）兜住。
	if class == policy.SubjectClassRoot && policy.IsDelegationAskTool(name) &&
		state.policyReady(cfg) && cfg.Mode != toolspermission.ModeFullAccess {
		if delegated {
			return toolspermission.ActionDeny, true
		}
		return toolspermission.ActionAsk, true
	}
	// 1b) **继承宿主默认**的被委派执行面（主体类 root，但 ctx 里带员工身份）：
	//     宿主的会话档位是主代理自己的选择，不是派发给它的授权——按 mandate 地板判
	//     （policy.DelegatedMandateAllows，见 permission_worker_gate.go）。显式授予
	//     仍然优先、显式 `!tag` 不翻案；ctl / adm / rw_desktop 不在沙箱授权契约里。
	//
	//     必须在 FullAccessFor 分支**之前**：宿主档位 full（含 rw_desktop）同样不得
	//     传染给被委派者。Mode=full_access（整套权限系统关闭）与未装配权责模型时保持
	//     旧行为（落回框架），不给"系统关闭"的现场新增限制。
	if delegated && class == policy.SubjectClassRoot &&
		cfg.Mode != toolspermission.ModeFullAccess && state.policyReady(cfg) {
		return state.delegatedMandateVerdict(ctx, cfg, class, subject, name, meta, argsJSON)
	}
	if class == policy.SubjectClassRoot && state.FullAccessFor(state.sessionFromContext(ctx)) {
		// full 档：**免审批**（不再问规则层），但危险命令的 deny 仍然硬拦——这是本轮
		// 相对旧实现（full = BypassAll，连 deny 一起绕过）的收紧。
		if result, _ := state.decideFor(subject, name, meta, argsJSON); result == toolspermission.ResultDeny {
			return toolspermission.ActionDeny, true
		}
		return toolspermission.ActionAllow, true
	}
	if !state.policyReady(cfg) {
		return "", false
	}
	if class == policy.SubjectClassSub {
		// 子代理没有"角色登记"这一维，授权面仍由配置的主体表 + 位判定表达：
		// 显式 deny 硬拦、位齐即授权（没有人类可问）、断位交回框架落成不可路由。
		if result, _ := state.decideFor(subject, name, meta, argsJSON); result == toolspermission.ResultDeny {
			return toolspermission.ActionDeny, true
		}
		if _, routed := policy.RoutePermissionGroup(cfg.Groups, name); !routed {
			return "", false
		}
		if !state.visibleFor(subject, name, meta) {
			return "", false
		}
		return toolspermission.ActionAllow, true
	}
	// 权限 v2 S3a：向量层已删除（callVector/CellsForVector/TierCells）。Enforce 本身
	// 已退役（gate() 把 Enforcer 置 nil），这里只剩主体位表读法，供迁移期诊断；
	// root 与 sub 的授权面不再由位表表达，交回框架/两旋钮。
	if class == policy.SubjectClassSub || class == policy.SubjectClassRoot {
		return "", false
	}
	// 2) 显式 deny 规则（危险命令）：最硬的一条，先判。
	if result, _ := state.decideFor(subject, name, meta, argsJSON); result == toolspermission.ResultDeny {
		return toolspermission.ActionDeny, true
	}
	group, _ := policy.RoutePermissionGroup(cfg.Groups, name)
	// 员工档：向量沉默的组问主体授权平面（未分封的族同样落到"平面没给位 → 拒绝"）。
	return state.workerVerdict(cfg, class, group)
}
