package server

import (
	"context"
	"encoding/json"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func handleToolCapabilitiesGet(ctx context.Context, s *Server, _ *connState, _ contracthub.Frame) (any, *contracthub.ProtocolError) {
	if s.opts.ToolCapabilities == nil {
		return nil, protocolError(LocalCodeMethodNotImplemented,
			"hub 未装配工具族开关处理器（ToolCapabilities）",
			"检查 boot/hubapp 装配路径")
	}
	snap, err := s.opts.ToolCapabilities.ToolCapabilities(ctx)
	if err != nil {
		return nil, protocolError(LocalCodeBadFrame, "读取工具族开关失败: "+err.Error(), "")
	}
	return &snap, nil
}

func handleToolCapabilitiesSet(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	if s.opts.ToolCapabilities == nil {
		return nil, protocolError(LocalCodeMethodNotImplemented,
			"hub 未装配工具族开关处理器（ToolCapabilities）",
			"检查 boot/hubapp 装配路径")
	}
	var params contracthub.ToolCapabilitiesSetParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "runtime.tool_capabilities.set 参数无法解析: "+err.Error(), "")
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(), "")
	}
	status, err := s.opts.ToolCapabilities.SetToolCapabilityEnabled(ctx, params.ID, params.Enabled)
	if err != nil {
		return nil, protocolError(LocalCodeBadFrame, "更新工具族开关失败: "+err.Error(), "")
	}
	return &status, nil
}

func handleBrowserAction(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.BrowserActionParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "browser.action 参数无法解析: "+err.Error(), "")
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(), "")
	}
	sessionID := strings.TrimSpace(params.SessionID)
	if sessionID == "" && params.Input != nil {
		sessionID = strings.TrimSpace(params.Input.SessionID)
	}
	if sessionID != "" {
		if raw, err := s.invokeHost(ctx, sessionID, apphub.UnitMethodBrowserAction, params, nil); err == nil {
			var result contracthub.BrowserActionResult
			if decErr := json.Unmarshal(raw, &result); decErr == nil {
				return &result, nil
			}
		}
	}
	if s.opts.BrowserActions == nil {
		return nil, protocolError(LocalCodeMethodNotImplemented,
			"hub 未装配受控浏览器动作处理器（BrowserActions）",
			"检查 boot/hubapp 装配路径")
	}
	result, err := s.opts.BrowserActions.HandleBrowserAction(ctx, params)
	if err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(), "")
	}
	return &result, nil
}
