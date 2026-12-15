package hubclient

import (
	"context"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// ToolCapabilities 查询进程级工具族开关（computer_use / browser_use）。
func (c *Client) ToolCapabilities(ctx context.Context) (dto.ToolCapabilitiesSnapshot, error) {
	reply, err := c.call(ctx, contracthub.MethodToolCapabilitiesGet, struct{}{})
	if err != nil {
		return dto.ToolCapabilitiesSnapshot{}, err
	}
	var result dto.ToolCapabilitiesSnapshot
	if err := reply.DecodeResult(&result); err != nil {
		return dto.ToolCapabilitiesSnapshot{}, fmt.Errorf("runtime.tool_capabilities 回执无法解析: %w", err)
	}
	return result, nil
}

// SetToolCapabilityEnabled 切换指定工具族的开关状态并落盘。
func (c *Client) SetToolCapabilityEnabled(ctx context.Context, id dto.ToolCapabilityID, enabled bool) (dto.ToolCapabilityStatus, error) {
	params := contracthub.ToolCapabilitiesSetParams{ID: id, Enabled: enabled}
	if err := params.Validate(); err != nil {
		return dto.ToolCapabilityStatus{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodToolCapabilitiesSet, params)
	if err != nil {
		return dto.ToolCapabilityStatus{}, err
	}
	var result dto.ToolCapabilityStatus
	if err := reply.DecodeResult(&result); err != nil {
		return dto.ToolCapabilityStatus{}, fmt.Errorf("runtime.tool_capabilities.set 回执无法解析: %w", err)
	}
	return result, nil
}

// ResetBrowserProfile 清空受控浏览器的独立持久化 Profile。
func (c *Client) ResetBrowserProfile(ctx context.Context) error {
	_, err := c.callBrowserAction(ctx, contracthub.BrowserActionParams{
		Action: contracthub.BrowserActionResetProfile,
	})
	return err
}

// BrowserProjection 拉取指定会话的最新浏览器投影帧。
func (c *Client) BrowserProjection(ctx context.Context, sessionID string) (dto.BrowserProjectionFrame, error) {
	result, err := c.callBrowserAction(ctx, contracthub.BrowserActionParams{
		Action:    contracthub.BrowserActionProjection,
		SessionID: strings.TrimSpace(sessionID),
	})
	if err != nil {
		return dto.BrowserProjectionFrame{}, err
	}
	if result.Frame != nil {
		return *result.Frame, nil
	}
	return dto.BrowserProjectionFrame{
		SessionID: strings.TrimSpace(sessionID),
		State:     dto.BrowserIdle,
	}, nil
}

// BrowserTabs 返回受控浏览器当前的标签页摘要列表。
func (c *Client) BrowserTabs(ctx context.Context, sessionID string) ([]dto.BrowserTabSummary, error) {
	result, err := c.callBrowserAction(ctx, contracthub.BrowserActionParams{
		Action:    contracthub.BrowserActionTabs,
		SessionID: strings.TrimSpace(sessionID),
	})
	if err != nil {
		return nil, err
	}
	return result.Tabs, nil
}

// BrowserFocusExternalWindow 唤起受控浏览器真实窗口到前台。
func (c *Client) BrowserFocusExternalWindow(ctx context.Context, tabID string) error {
	_, err := c.callBrowserAction(ctx, contracthub.BrowserActionParams{
		Action: contracthub.BrowserActionFocus,
		TabID:  strings.TrimSpace(tabID),
	})
	return err
}

// BrowserResolveHandoff 完成或取消人工接管（action = "resume" | "abort"）。
// sessionID 是携带该浏览器的会话（板据此把动作路由到拥有浏览器的 sessiond 宿主）。
func (c *Client) BrowserResolveHandoff(ctx context.Context, sessionID, requestID, action string) error {
	_, err := c.callBrowserAction(ctx, contracthub.BrowserActionParams{
		Action:    contracthub.BrowserActionHandoff,
		SessionID: strings.TrimSpace(sessionID),
		RequestID: strings.TrimSpace(requestID),
		Decision:  strings.TrimSpace(action),
	})
	return err
}

// BrowserUserInput 派发用户在右栏受控浏览器画布上的直接键鼠/滚轮输入。
func (c *Client) BrowserUserInput(ctx context.Context, input dto.BrowserUserInput) (dto.BrowserProjectionFrame, error) {
	copyInput := input
	result, err := c.callBrowserAction(ctx, contracthub.BrowserActionParams{
		Action:    contracthub.BrowserActionUserInput,
		SessionID: strings.TrimSpace(input.SessionID),
		TabID:     strings.TrimSpace(input.TabID),
		Input:     &copyInput,
	})
	if err != nil {
		return dto.BrowserProjectionFrame{}, err
	}
	if result.Frame != nil {
		return *result.Frame, nil
	}
	return dto.BrowserProjectionFrame{
		SessionID: strings.TrimSpace(input.SessionID),
		TabID:     strings.TrimSpace(input.TabID),
		State:     dto.BrowserIdle,
	}, nil
}

func (c *Client) callBrowserAction(ctx context.Context, params contracthub.BrowserActionParams) (contracthub.BrowserActionResult, error) {
	if err := params.Validate(); err != nil {
		return contracthub.BrowserActionResult{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodBrowserAction, params)
	if err != nil {
		return contracthub.BrowserActionResult{}, err
	}
	var result contracthub.BrowserActionResult
	if err := reply.DecodeResult(&result); err != nil {
		return contracthub.BrowserActionResult{}, fmt.Errorf("browser.action 回执无法解析: %w", err)
	}
	return result, nil
}
