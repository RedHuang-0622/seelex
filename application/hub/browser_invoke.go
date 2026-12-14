package hub

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// UnitMethodBrowserAction 是板经 host.invoke 隧道向 sessiond 分发受控浏览器动作的单元方法名。
const UnitMethodBrowserAction = "browser.action"

// ToolCapabilityHandler 是板侧进程级工具族开关（runtime-limits.json）读写接口，由 boot/hubapp 注入。
type ToolCapabilityHandler interface {
	ToolCapabilities(ctx context.Context) (dto.ToolCapabilitiesSnapshot, error)
	SetToolCapabilityEnabled(ctx context.Context, id dto.ToolCapabilityID, enabled bool) (dto.ToolCapabilityStatus, error)
}

// BrowserActionHandler 是板侧受控浏览器控制兜底接口（宿主未在线或跨会话操作时使用），由 boot/hubapp 注入。
type BrowserActionHandler interface {
	HandleBrowserAction(ctx context.Context, params contracthub.BrowserActionParams) (contracthub.BrowserActionResult, error)
}
