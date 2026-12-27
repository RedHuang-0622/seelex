package gui

import (
	"errors"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// ToolCapabilities 返回进程级工具族（computer_use / browser_use）的当前开关状态。
func (bridge *Bridge) ToolCapabilities() (dto.ToolCapabilitiesSnapshot, error) {
	if bridge.deps.ToolCapabilities == nil {
		return dto.ToolCapabilitiesSnapshot{}, errors.New("当前未装配工具族开关读面")
	}
	return bridge.deps.ToolCapabilities.ToolCapabilities(bridge.requestContext())
}

// SetToolCapabilityEnabled 开关指定工具族（先写 runtime-limits.json，失败整步不改），返回生效状态。
func (bridge *Bridge) SetToolCapabilityEnabled(id string, enabled bool) (dto.ToolCapabilityStatus, error) {
	capID := dto.ToolCapabilityID(strings.TrimSpace(id))
	if capID != dto.ToolCapabilityComputerUse && capID != dto.ToolCapabilityBrowserUse {
		return dto.ToolCapabilityStatus{}, errors.New("未知的工具族标识: " + id)
	}
	if bridge.deps.ToolCapabilities == nil {
		return dto.ToolCapabilityStatus{}, errors.New("当前未装配工具族开关写面")
	}
	return bridge.deps.ToolCapabilities.SetToolCapabilityEnabled(bridge.requestContext(), capID, enabled)
}

// ResetBrowserProfile 清空受控浏览器的独立持久化 Profile。
func (bridge *Bridge) ResetBrowserProfile() error {
	if bridge.deps.ToolCapabilities == nil {
		return nil
	}
	return bridge.deps.ToolCapabilities.ResetBrowserProfile(bridge.requestContext())
}

// BrowserProjection 拉取指定会话的最新浏览器投影画面与 Agent 光标状态。
func (bridge *Bridge) BrowserProjection(sessionID string) (dto.BrowserProjectionFrame, error) {
	if bridge.deps.BrowserProjection != nil {
		return bridge.deps.BrowserProjection.BrowserProjection(bridge.requestContext(), strings.TrimSpace(sessionID))
	}
	return dto.BrowserProjectionFrame{
		SessionID: strings.TrimSpace(sessionID),
		State:     dto.BrowserIdle,
	}, nil
}

// BrowserTabs 返回受控浏览器当前的标签页摘要列表。
func (bridge *Bridge) BrowserTabs(sessionID string) ([]dto.BrowserTabSummary, error) {
	if bridge.deps.BrowserProjection != nil {
		return bridge.deps.BrowserProjection.BrowserTabs(bridge.requestContext(), strings.TrimSpace(sessionID))
	}
	return []dto.BrowserTabSummary{}, nil
}

// BrowserFocusExternalWindow 唤起受控浏览器真实窗口到前台供人工接管。
func (bridge *Bridge) BrowserFocusExternalWindow(tabID string) error {
	if bridge.deps.BrowserProjection == nil {
		return errors.New("当前未装配后台浏览器投影服务")
	}
	return bridge.deps.BrowserProjection.BrowserFocusExternalWindow(bridge.requestContext(), strings.TrimSpace(tabID))
}

// BrowserResolveHandoff 完成或取消人工接管（action = "resume" | "abort"）。
// sessionID 是所属会话：板据此路由到拥有受控浏览器的会话宿主，不得丢成空值走板侧兜底。
func (bridge *Bridge) BrowserResolveHandoff(sessionID, requestID, action string) error {
	if bridge.deps.BrowserProjection == nil {
		return errors.New("当前未装配后台浏览器投影服务")
	}
	return bridge.deps.BrowserProjection.BrowserResolveHandoff(
		bridge.requestContext(), strings.TrimSpace(sessionID), strings.TrimSpace(requestID), strings.TrimSpace(action))
}

// BrowserUserInput 将用户在右栏「后台浏览器」画布上的点击、滚轮、键盘或跳转操作经端口派发给后台受控浏览器，
// 并返回刷新后的画面帧。
func (bridge *Bridge) BrowserUserInput(input dto.BrowserUserInput) (dto.BrowserProjectionFrame, error) {
	if bridge.deps.BrowserProjection == nil {
		return dto.BrowserProjectionFrame{}, errors.New("当前未装配后台浏览器输入服务")
	}
	return bridge.deps.BrowserProjection.BrowserUserInput(bridge.requestContext(), input)
}
