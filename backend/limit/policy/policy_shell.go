// 委派面工具名单与默认权责配置的装配入口。
//
// 为什么单独成文件：`policy.go` 已到行数预算（contract/architecture_test.go 的
// oversizedFileBudget，「要长大先拆」）。这里只放"哪些工具是委派点"这份名单与
// 默认配置的纯装配，不碰路由组表。
//
// 权限 v2 S3b（2026-11-22）：规则表层（按壳折叠的 bash allowlist、写类工具 ask、
// 危险命令 deny、委派点 ask 规则）已整层删除——判定只走 defaultpolicy.Judge 的
// 两旋钮 + 工具声明（decls.go），`PermissionConfig.Rules` 不再参与判定。

package policy

import (
	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
)

// delegationAskTools 是"委派面"工具的**唯一名单**：人类确认发生在"要不要派"
// 这一步（subagents_dispatch = 子代理派发；goal_plan/subagent_dispatch = 计划编排与
// 子代理派发；session_spawn / job_send = 新作业契约里的下级会话派发与追问），
// 而不是被委派者执行的每一步。
//
// 名单只有这一份：声明表（decls.go）按它给 `AlwaysAsk: true`（判定实际读这一份），
// 执行门的委派面测试也读它——委派点必须**在任何档位（含 full）**问人，
// 因为"全权"是对执行面的授权，不是对"再派一个 agent"的授权。
var delegationAskTools = []string{
	"goal_plan",
	"subagent_dispatch",
	"subagents_dispatch",
	"session_spawn",
	"job_send",
}

// DelegationAskTools 返回委派面工具名单（稳定顺序的拷贝）。
func DelegationAskTools() []string {
	return append([]string(nil), delegationAskTools...)
}

// IsDelegationAskTool 报告某工具是否属于委派面（"要不要派"的那一步）。
func IsDelegationAskTool(name string) bool {
	for _, tool := range delegationAskTools {
		if tool == name {
			return true
		}
	}
	return false
}

// DefaultPermissionConfig 是 manual 模式的默认权责配置：路由组表 + 缺位口径。
//
// 规则表层已随权限 v2 S3b 删除：`Rules` 为空，判定不读它（委派点 ask 由声明表的
// `AlwaysAsk` 表达）。调用方可在其上叠加旧 seele.yaml 的 `permission.mode` 覆盖
// （MergePermissionConfig）；规则/分组/主体键容忍解析但不参与判定。
func DefaultPermissionConfig() toolspermission.PermissionConfig {
	return toolspermission.PermissionConfig{
		Mode:       toolspermission.ModeManual,
		Groups:     DefaultPermissionGroupList(),
		MissingBit: toolspermission.ActionAsk,
	}
}
