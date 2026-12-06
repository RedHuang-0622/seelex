package session

import (
	"strings"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// ProviderRoleForEvent 把存储事件映射为 provider 可见 role（AT9 唯一判据）：
// 只有真实用户输入是 user；任务/plan/goal/subagent 的 internal/context 状态材料一律以 system 进入请求。
func ProviderRoleForEvent(event protocol.TranscriptEvent) string {
	if event.Role == "system" {
		return "system"
	}
	if strings.Contains(event.Content, "<!-- seelex:active-skill:") {
		return event.Role
	}
	if event.Kind == protocol.TranscriptEventKindInternal || event.Role == "internal_user" || event.Role == "context" {
		return "system"
	}
	return event.Role
}

// ProviderContentForEvent 返回事件在 provider wire 上的真实正文（唯一判据）：
// ProviderContent 非空时以它为准，否则正文即 Content。
func ProviderContentForEvent(event protocol.TranscriptEvent) string {
	if event.ProviderContent != "" {
		return event.ProviderContent
	}
	return event.Content
}
