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

// PermissionRulesForShell 按**实际壳**给出同一张规则表。
//
// 除"免打断读命令"那一层之外，其余层（写类工具 ask、危险命令 deny、越界命令 ask）
// 与壳无关，只有一份——两处各写一遍必然漂移。
func PermissionRulesForShell(kind ShellKind) []toolspermission.PermissionRule {
	allow := bashAllowListForShell(kind)
	return []toolspermission.PermissionRule{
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
}

// DefaultPermissionConfig 是 manual 模式的默认权责配置：分组 + 主体 + 缺位口径
// （缺位 = ask；子代理侧由 Enforcer 落成"直接拒绝"，员工侧落成"执行选择页面"）
// + 最细粒度规则。调用方（main.go）在其上叠加 seele.yaml 的 permission 段覆盖。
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
		Subjects:   DefaultPermissionSubjects(),
		MissingBit: toolspermission.ActionAsk,
		Rules:      PermissionRulesForShell(kind),
	}
}
