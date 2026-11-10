package shared

import (
	"strings"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// Sessiond role, kind and policy vocabulary shared by sessiondapp and hubapp.
const (
	SessiondRoleSession    = "session"
	SessiondRoleSubsession = "subsession"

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
