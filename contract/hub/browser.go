package hub

import (
	"errors"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// ToolCapabilitiesSetParams 是 `runtime.tool_capabilities.set` 的入参。
type ToolCapabilitiesSetParams struct {
	ID      dto.ToolCapabilityID `json:"id"`
	Enabled bool                 `json:"enabled"`
}

func (p ToolCapabilitiesSetParams) Validate() error {
	switch p.ID {
	case dto.ToolCapabilityComputerUse, dto.ToolCapabilityBrowserUse:
		return nil
	default:
		return errors.New("id 必须是 computer_use 或 browser_use")
	}
}

// BrowserActionKind 枚举 `browser.action` 支持的控制操作。
type BrowserActionKind string

const (
	BrowserActionProjection   BrowserActionKind = "projection"
	BrowserActionTabs         BrowserActionKind = "tabs"
	BrowserActionFocus        BrowserActionKind = "focus"
	BrowserActionHandoff      BrowserActionKind = "handoff"
	BrowserActionUserInput    BrowserActionKind = "user_input"
	BrowserActionResetProfile BrowserActionKind = "reset_profile"
)

// BrowserActionParams 是 `browser.action`（驱动 → 板 → sessiond）的统一载荷。
type BrowserActionParams struct {
	Action    BrowserActionKind     `json:"action"`
	SessionID string                `json:"session_id,omitempty"`
	TabID     string                `json:"tab_id,omitempty"`
	RequestID string                `json:"request_id,omitempty"`
	Decision  string                `json:"decision,omitempty"`
	Input     *dto.BrowserUserInput `json:"input,omitempty"`
}

func (p BrowserActionParams) Validate() error {
	switch BrowserActionKind(strings.TrimSpace(string(p.Action))) {
	case BrowserActionProjection, BrowserActionTabs, BrowserActionFocus,
		BrowserActionHandoff, BrowserActionUserInput, BrowserActionResetProfile:
		return nil
	default:
		return errors.New("未知的 browser.action 类型")
	}
}

// BrowserActionResult 是 `browser.action` 的统一回执。
type BrowserActionResult struct {
	Frame *dto.BrowserProjectionFrame `json:"frame,omitempty"`
	Tabs  []dto.BrowserTabSummary     `json:"tabs,omitempty"`
}
