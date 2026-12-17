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

// delegationTools 是"委派面"工具的**唯一名单**：人类确认发生在"要不要派"
// 这一步（session_spawn / job_send = 下级会话派发与追问），
// 而不是被委派者执行的每一步。
//
// 2026-12-17 用户裁决：委派点**跟着会话权限档走**，不再结构性 AlwaysAsk——
// 声明表（decls.go）按这份名单把它们声明为 FSWrite|Proc + Dangerous（不带
// AlwaysAsk）：full 放行不开卡、confirm/auto_high 仍问人一次、plan 沙箱拒绝、
// 被委派面 ask→deny 零卡。名单本身只用于识别委派面（测试与审查），判定实际读
// 的是声明表。
var delegationTools = []string{
	"session_spawn",
	"job_send",
}

// DelegationTools 返回委派面工具名单（稳定顺序的拷贝）。
func DelegationTools() []string {
	return append([]string(nil), delegationTools...)
}

// IsDelegationTool 报告某工具是否属于委派面（"要不要派"的那一步）。
func IsDelegationTool(name string) bool {
	for _, tool := range delegationTools {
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
