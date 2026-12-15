package contract

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// ToolCapabilityStore 把界面上改过的工具族开关（computer_use / browser_use）落到宿主覆盖层。
type ToolCapabilityStore interface {
	SaveToolCapabilityEnabled(id dto.ToolCapabilityID, enabled bool) error
}

// ToolCapabilityActions 定义工具族开关的读/写窄端口。
type ToolCapabilityActions interface {
	ToolCapabilities(ctx context.Context) (dto.ToolCapabilitiesSnapshot, error)
	SetToolCapabilityEnabled(ctx context.Context, id dto.ToolCapabilityID, enabled bool) (dto.ToolCapabilityStatus, error)
	ResetBrowserProfile(ctx context.Context) error
}

// BrowserProjectionActions 定义受控浏览器投影查询与人工接管（HITL）窄端口。
type BrowserProjectionActions interface {
	BrowserProjection(ctx context.Context, sessionID string) (dto.BrowserProjectionFrame, error)
	BrowserTabs(ctx context.Context, sessionID string) ([]dto.BrowserTabSummary, error)
	BrowserFocusExternalWindow(ctx context.Context, tabID string) error
	BrowserResolveHandoff(ctx context.Context, sessionID, requestID, action string) error
}
