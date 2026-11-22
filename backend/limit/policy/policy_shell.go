// shell 相关的权限默认值：bash allowlist、按 shell 的 rules 与整份 config。
//
// 为什么单独成文件：`policy.go` 已到行数预算（contract/architecture_test.go 的
// oversizedFileBudget，「要长大先拆」）。这一段是"按 shell 方言给默认值"的纯函数，
// 与上面的组/主体/规则表无交叉，整块搬出只改位置、不改一行逻辑。

package policy

import (
	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
)

// bashAllowListForShell 折出这一档壳的免打断模式（共享槽 + 方言槽）。
func bashAllowListForShell(kind ShellKind) []string {
	dialect := bashAllowPatterns.POSIX
	switch kind {
	case ShellPowerShell:
		dialect = bashAllowPatterns.PowerShell
	case ShellCmd:
		dialect = bashAllowPatterns.Cmd
	}
	patterns := make([]string, 0, len(bashAllowPatterns.Shared)+len(dialect))
	patterns = append(patterns, bashAllowPatterns.Shared...)
	return append(patterns, dialect...)
}

// delegationAskTools 是"委派面"工具的**唯一名单**：人类确认发生在"要不要派"
// 这一步（fork_subagents = 子代理派发；team_plan/team_dispatch = teammate 编排与
// worker 派发），而不是被委派者执行的每一步。
//
// 名单只有这一份：规则表由它派生（框架判定路径），执行门（backend/tool/registry
// 的 Enforce）也读它——委派点必须**在任何档位（含 full）**问人，因为"全权"是
// 对执行面的授权，不是对"再派一个 agent"的授权。
var delegationAskTools = []string{
	"fork_subagents",
	"team_plan",
	"team_dispatch",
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

// AppendDelegationAskRules 把委派点 ask 并进一张规则表，并保持"尾部 deny 块"不变式：
//
//   - 一般情况追加在末尾（LMRW 最后匹配胜出 → 配置里的同名规则不能把委派点关掉）；
//   - 若规则表以 deny 结尾，则插在**尾部连续 deny 块之前**——deny 必须仍是最后匹配
//     （见 policy_test 的 TestDenyRulesComeLast）。
//
// 两条纪律共用这一份实现：PermissionRulesForShell 与组合根的 MergePermissionConfig
// 都调它，顺序判据只写一处。
func AppendDelegationAskRules(rules []toolspermission.PermissionRule) []toolspermission.PermissionRule {
	delegation := DelegationAskRules()
	cut := len(rules)
	for cut > 0 && rules[cut-1].Action == toolspermission.ActionDeny {
		cut--
	}
	combined := make([]toolspermission.PermissionRule, 0, len(rules)+len(delegation))
	combined = append(combined, rules[:cut]...)
	combined = append(combined, delegation...)
	combined = append(combined, rules[cut:]...)
	return combined
}

// DelegationAskRules 把委派面名单折成规则表里的最细粒度覆盖（逐工具 ActionAsk）。
//
// 为什么用规则而不是改组默认：ctl 组里还有 task_complete / team_join / ask_approve
// 等一大批"执行控制"工具，委派点的 ask 只属于这三个具体工具。
//
// 并入规则表请走 AppendDelegationAskRules（它负责把 ask 放在尾部 deny 块之前）。
func DelegationAskRules() []toolspermission.PermissionRule {
	tools := DelegationAskTools()
	rules := make([]toolspermission.PermissionRule, 0, len(tools))
	for _, tool := range tools {
		rules = append(rules, toolspermission.PermissionRule{ToolName: tool, Action: toolspermission.ActionAsk})
	}
	return rules
}

// PermissionRulesForShell 按**实际壳**给出同一张规则表。
//
// 除"免打断读命令"那一层之外，其余层（写类工具 ask、委派点 ask、危险命令 deny、
// 越界命令 ask）与壳无关，只有一份——两处各写一遍必然漂移。
func PermissionRulesForShell(kind ShellKind) []toolspermission.PermissionRule {
	allow := bashAllowListForShell(kind)
	rules := []toolspermission.PermissionRule{
		// 写盘 / 扩能力的工具：生效前需要人类过目。
		{ToolName: "write_file", Action: toolspermission.ActionAsk},
		{ToolName: "edit_file", Action: toolspermission.ActionAsk},
		{ToolName: "plugin_create", Action: toolspermission.ActionAsk},
		{ToolName: "skill_create", Action: toolspermission.ActionAsk},

		// bash 能力白名单：安全命令直接执行，越界命令问人，危险命令拒绝。
		//
		// 口径同时覆盖 bash_bg（后台受管命令）——它跑的是同一类命令，只是活过这一轮。
		// 这张模式表就是"免打断的读命令"的**唯一落点**（bash_read 已删除）：模式匹配
		// 弱于服务端分类，因此这里刻意只放保守形态（无管道、无重定向、无替换），
		// 越界就退化成问人——宁可多弹一次审批，也不要"挂着只读名牌的写命令"。
		{ToolName: "bash", Action: toolspermission.ActionAsk},
		{ToolName: "bash_bg", Action: toolspermission.ActionAsk},
		{
			ToolName: "bash",
			Patterns: allow,
			Action:   toolspermission.ActionAllow,
		},
		{
			ToolName: "bash_bg",
			Patterns: allow,
			Action:   toolspermission.ActionAllow,
		},
		{
			ToolName: "bash",
			Patterns: []string{"npm install *", "npm ci*", "make *", "docker *", "rm *", "mv *", "chmod *", "chown *"},
			Action:   toolspermission.ActionAsk,
		},
		{
			ToolName: "bash_bg",
			Patterns: []string{"npm install *", "npm ci*", "make *", "docker *", "rm *", "mv *", "chmod *", "chown *"},
			Action:   toolspermission.ActionAsk,
		},
		{
			ToolName: "bash",
			Patterns: []string{"rm -rf /*", "rm -fr /*", ":(){ :|:& };:", "dd if=* of=*", "mkfs*", "shutdown*", "reboot*"},
			Action:   toolspermission.ActionDeny,
		},
		{
			ToolName: "bash_bg",
			Patterns: []string{"rm -rf /*", "rm -fr /*", ":(){ :|:& };:", "dd if=* of=*", "mkfs*", "shutdown*", "reboot*"},
			Action:   toolspermission.ActionDeny,
		},
	}
	// 委派点 ask 经统一入口并入：它排在尾部 deny 块之前，配置里的同名规则盖不掉它。
	return AppendDelegationAskRules(rules)
}

// DefaultPermissionConfig 是 manual 模式的默认权责配置：分组 + 主体 + 缺位口径
// （缺位 = ask；被委派执行面——sub / emp_*——不弹卡，由 Enforcer 直接拒绝并回一条
// 结构化理由）+ 最细粒度规则（含委派点 ask）。调用方（main.go）在其上叠加
// seele.yaml 的 permission 段覆盖。
func DefaultPermissionConfig() toolspermission.PermissionConfig {
	return PermissionConfigForShell(ShellBash)
}

// PermissionConfigForShell 按**装配期解析出的实际壳**装配默认权责配置（组合根用它）。
//
// 与 DefaultPermissionConfig 的关系：同一份实现，只有"免打断读命令"那一层随方言变
// （见 PermissionRulesForShell）。默认入口保持 POSIX 口径，好让用例与其它宿主的行为
// 与宿主机器无关。
func PermissionConfigForShell(kind ShellKind) toolspermission.PermissionConfig {
	return toolspermission.PermissionConfig{
		Mode:       toolspermission.ModeManual,
		Groups:     DefaultPermissionGroupList(),
		MissingBit: toolspermission.ActionAsk,
		Rules:      PermissionRulesForShell(kind),
		// Subjects 随主体层在权限 v2 S3a 删除：主体 → 组 → 位的授权账本不再存在。
		// 规则表与分组表保留到 S3b（档位/规则退场）之前，仍作为框架 checker 的
		// 装配输入（判定 v2 走 defaultpolicy.Judge，不读它们）。
	}
}
