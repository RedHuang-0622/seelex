package shared

import (
	"strings"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// Sessiond role, kind and policy vocabulary shared by sessiondapp and hubapp.
const (
	SessiondRoleSession    = "session"
	SessiondRoleSubsession = "subsession"
	// SessiondRoleWorker 是 Dot 派工 Worker 的顶层执行角色：无父、带 Agent Profile
	// spec、走 teammate 装配/被委派执行面（零审批卡、按插件 include 收窄工具）。
	SessiondRoleWorker = "worker"
	// SessiondRoleDotSession 是 Dot 纯聊天管家进程的角色（v30 D8）：与 session
	// 同一套宿主内核（sessiondapp.RunSessiond），但进程应用名独立为
	// seelex-dot-sessiond，工具面按纯管家白名单物理拔手（Dot 本体不看代码）。
	SessiondRoleDotSession = "dot-session"

	SessiondKindSubagent = "subagent"
	SessiondKindTeammate = "teammate"

	ToolsPolicyReadOnly  = "readonly"
	ToolsPolicyReadWrite = "readwrite"
)

// OrUnknown 把空字符串换成 "unknown" 占位（诊断与日志用）。
//
// 词表来源 contract/protocol.Unknown（唯一来源）；原件在 boot/sessiondapp
// （proposal.go），随 M2（docs/2026-11-10-gui-slimming/plan.md）下沉到 shared：
// 编排面的诊断读数需要它，但不链接 sessiond 实现。
func OrUnknown(value string) string {
	if strings.TrimSpace(value) == "" {
		return protocol.Unknown
	}
	return value
}
