package gui

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/RedHuang-0622/seelex/backend/limit/overlay"
	"github.com/RedHuang-0622/seelex/backend/tool/browser"
	"github.com/RedHuang-0622/seelex/backend/tool/computer"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

func (bridge *Bridge) capabilityOverlayPath() string {
	if strings.TrimSpace(bridge.appearancePath) != "" {
		return overlay.Path(filepath.Dir(bridge.appearancePath))
	}
	if strings.TrimSpace(bridge.iconPreferencesPath) != "" {
		return overlay.Path(filepath.Dir(bridge.iconPreferencesPath))
	}
	return ""
}

func defaultToolCapabilityStatus(ov overlay.Overlay, id dto.ToolCapabilityID) dto.ToolCapabilityStatus {
	status := overlay.ResolveCapabilityEnabled(ov, id, true)
	switch id {
	case dto.ToolCapabilityComputerUse:
		if !computer.Supported() {
			status.Effective = false
			status.LockReason = "当前平台不支持桌面控制"
		}
		status.ToolNames = []string{
			computer.ToolScreenshot, computer.ToolWindows, computer.ToolScrollTargets,
			computer.ToolFocus, computer.ToolClick, computer.ToolMove, computer.ToolDrag,
			computer.ToolScroll, computer.ToolType, computer.ToolKeys, computer.ToolWait,
		}
	case dto.ToolCapabilityBrowserUse:
		status.ToolNames = browser.AllToolNames()
	}
	return status
}

// ToolCapabilities 返回进程级工具族（computer_use / browser_use）的当前开关状态。
func (bridge *Bridge) ToolCapabilities() (dto.ToolCapabilitiesSnapshot, error) {
	if bridge.deps.ToolCapabilities != nil {
		return bridge.deps.ToolCapabilities.ToolCapabilities(bridge.requestContext())
	}
	ov := overlay.Read(bridge.capabilityOverlayPath())
	return dto.ToolCapabilitiesSnapshot{
		Capabilities: []dto.ToolCapabilityStatus{
			defaultToolCapabilityStatus(ov, dto.ToolCapabilityComputerUse),
			defaultToolCapabilityStatus(ov, dto.ToolCapabilityBrowserUse),
		},
	}, nil
}

// SetToolCapabilityEnabled 开关指定工具族（先写 runtime-limits.json，失败整步不改），返回生效状态。
func (bridge *Bridge) SetToolCapabilityEnabled(id string, enabled bool) (dto.ToolCapabilityStatus, error) {
	capID := dto.ToolCapabilityID(strings.TrimSpace(id))
	if capID != dto.ToolCapabilityComputerUse && capID != dto.ToolCapabilityBrowserUse {
		return dto.ToolCapabilityStatus{}, errors.New("未知的工具族标识: " + id)
	}
	if bridge.deps.ToolCapabilities != nil {
		return bridge.deps.ToolCapabilities.SetToolCapabilityEnabled(bridge.requestContext(), capID, enabled)
	}
	path := bridge.capabilityOverlayPath()
	if path != "" {
		if err := overlay.WriteToolCapabilityEnabled(path, capID, enabled); err != nil {
			return dto.ToolCapabilityStatus{}, err
		}
	}
	ov := overlay.Read(path)
	return defaultToolCapabilityStatus(ov, capID), nil
}

// ResetBrowserProfile 清空受控浏览器的独立持久化 Profile。
func (bridge *Bridge) ResetBrowserProfile() error {
	if bridge.deps.ToolCapabilities != nil {
		return bridge.deps.ToolCapabilities.ResetBrowserProfile(bridge.requestContext())
	}
	return nil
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
	return nil, nil
}

// BrowserFocusExternalWindow 唤起受控浏览器真实窗口到前台供人工接管。
func (bridge *Bridge) BrowserFocusExternalWindow(tabID string) error {
	if bridge.deps.BrowserProjection == nil {
		return errors.New("当前未装配后台浏览器投影服务")
	}
	return bridge.deps.BrowserProjection.BrowserFocusExternalWindow(bridge.requestContext(), strings.TrimSpace(tabID))
}

// BrowserResolveHandoff 完成或取消人工接管（action = "resume" | "abort"）。
func (bridge *Bridge) BrowserResolveHandoff(requestID, action string) error {
	if bridge.deps.BrowserProjection == nil {
		return errors.New("当前未装配后台浏览器投影服务")
	}
	return bridge.deps.BrowserProjection.BrowserResolveHandoff(bridge.requestContext(), strings.TrimSpace(requestID), strings.TrimSpace(action))
}

func (bridge *Bridge) browserCandidateDataRoots() []string {
	var roots []string
	if p := bridge.capabilityOverlayPath(); p != "" {
		dir := filepath.Dir(p)
		parentSeelex := filepath.Join(filepath.Dir(dir), ".seelex")
		roots = append(roots,
			dir,
			filepath.Join(dir, "sessions"),
			parentSeelex,
			filepath.Join(parentSeelex, "sessions"),
		)
	}
	roots = append(roots,
		".seelex",
		filepath.Join(".seelex", "sessions"),
		filepath.Join("dist", "seelex-gui-dev", ".seelex"),
		filepath.Join("dist", "seelex-gui-dev", ".seelex", "sessions"),
	)
	return roots
}

// BrowserUserInput 将用户在右栏「后台浏览器」画布上的点击、滚轮、键盘或跳转操作直接派发给后台受控浏览器，
// 并返回刷新后的画面帧。
func (bridge *Bridge) BrowserUserInput(input dto.BrowserUserInput) (dto.BrowserProjectionFrame, error) {
	wsURL, err := browser.ResolveDevToolsWSURL(bridge.browserCandidateDataRoots()...)
	if err != nil {
		return dto.BrowserProjectionFrame{}, err
	}
	return browser.DispatchUserInput(bridge.requestContext(), wsURL, input)
}
