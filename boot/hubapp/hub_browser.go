package hubapp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/RedHuang-0622/seelex/backend/limit/overlay"
	"github.com/RedHuang-0622/seelex/backend/tool/browser"
	"github.com/RedHuang-0622/seelex/backend/tool/computer"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type hubBrowserBridge struct {
	dataRoot string
}

func newHubBrowserBridge(dataRoot string) *hubBrowserBridge {
	return &hubBrowserBridge{dataRoot: strings.TrimSpace(dataRoot)}
}

func (b *hubBrowserBridge) overlayPath() string {
	if b.dataRoot == "" {
		return ""
	}
	return overlay.Path(b.dataRoot)
}

func toolCapabilityStatusFromOverlay(ov overlay.Overlay, id dto.ToolCapabilityID) dto.ToolCapabilityStatus {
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

func (b *hubBrowserBridge) ToolCapabilities(_ context.Context) (dto.ToolCapabilitiesSnapshot, error) {
	ov := overlay.Read(b.overlayPath())
	return dto.ToolCapabilitiesSnapshot{
		Capabilities: []dto.ToolCapabilityStatus{
			toolCapabilityStatusFromOverlay(ov, dto.ToolCapabilityComputerUse),
			toolCapabilityStatusFromOverlay(ov, dto.ToolCapabilityBrowserUse),
		},
	}, nil
}

func (b *hubBrowserBridge) SetToolCapabilityEnabled(_ context.Context, id dto.ToolCapabilityID, enabled bool) (dto.ToolCapabilityStatus, error) {
	path := b.overlayPath()
	if path != "" {
		if err := overlay.WriteToolCapabilityEnabled(path, id, enabled); err != nil {
			return dto.ToolCapabilityStatus{}, err
		}
	}
	ov := overlay.Read(path)
	return toolCapabilityStatusFromOverlay(ov, id), nil
}

func (b *hubBrowserBridge) candidateDataRoots() []string {
	var roots []string
	if b.dataRoot != "" {
		roots = append(roots, b.dataRoot, filepath.Join(b.dataRoot, "sessions"))
	}
	roots = append(roots, ".seelex", filepath.Join(".seelex", "sessions"))
	return roots
}

func (b *hubBrowserBridge) HandleBrowserAction(ctx context.Context, params contracthub.BrowserActionParams) (contracthub.BrowserActionResult, error) {
	switch params.Action {
	case contracthub.BrowserActionProjection:
		return contracthub.BrowserActionResult{
			Frame: &dto.BrowserProjectionFrame{
				SessionID: strings.TrimSpace(params.SessionID),
				State:     dto.BrowserIdle,
			},
		}, nil
	case contracthub.BrowserActionTabs:
		return contracthub.BrowserActionResult{}, nil
	case contracthub.BrowserActionResetProfile:
		if b.dataRoot != "" {
			_ = os.RemoveAll(filepath.Join(b.dataRoot, "browser-profile"))
		}
		return contracthub.BrowserActionResult{}, nil
	case contracthub.BrowserActionUserInput:
		if params.Input == nil {
			return contracthub.BrowserActionResult{}, errors.New("browser.action(user_input): 缺少 input")
		}
		wsURL, err := browser.ResolveDevToolsWSURL(b.candidateDataRoots()...)
		if err != nil {
			return contracthub.BrowserActionResult{}, err
		}
		frame, err := browser.DispatchUserInput(ctx, wsURL, *params.Input)
		if err != nil {
			return contracthub.BrowserActionResult{}, err
		}
		return contracthub.BrowserActionResult{Frame: &frame}, nil
	case contracthub.BrowserActionHandoff:
		return contracthub.BrowserActionResult{}, errors.New(
			"browser.action(handoff): 人工接管属于拥有该浏览器的会话宿主，板侧兜底无法完成；" +
				"请确认该会话宿主在线且请求携带 session_id")
	default:
		return contracthub.BrowserActionResult{}, fmt.Errorf(
			"browser.action(%s) 无法在板侧兜底执行：当前会话未驻留受控浏览器宿主", params.Action)
	}
}
