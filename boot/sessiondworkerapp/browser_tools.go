package sessiondworkerapp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/backend/limit/overlay"
	"github.com/RedHuang-0622/seelex/backend/tool/browser"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// registerBrowserTools 在工程会话宿主（seelex-sessiond）装配 browser_use 工具族。
// 复用 overlay.ResolveCapabilityEnabled 实现「环境变量 > runtime-limits.json > 默认开启」的单一判据。
func registerBrowserTools(r *assemble.Runtime, dataRoot string, table shared.RoleAssembly) {
	if r == nil || !table.RegisterBuiltinTools {
		return
	}
	ovPath := ""
	if strings.TrimSpace(dataRoot) != "" {
		ovPath = overlay.Path(dataRoot)
	}
	isEnabled := func() bool {
		ov := overlay.Read(ovPath)
		return overlay.ResolveCapabilityEnabled(ov, dto.ToolCapabilityBrowserUse, true).Effective
	}
	if !isEnabled() {
		return
	}
	media := r.ComposerMedia()
	if media == nil {
		return
	}
	mgr := browser.NewManager(dataRoot, func(frame dto.BrowserProjectionFrame) {
		r.PublishLiveEvent(string(protocol.EventBrowserProjection), frame.SessionID, frame)
	})
	r.SetBrowserActionHandler(newBrowserActionInvokeHandler(mgr, dataRoot))
	browser.NewTools(browser.Deps{
		Manager:   mgr,
		IsEnabled: isEnabled,
		Register:  r.RegisterTool,
		StoreMedia: func(data []byte, mimeType string) (string, error) {
			stored, err := media.StoreMedia(context.Background(), dto.MediaAsset{
				Name:     "browser-snapshot.jpg",
				MimeType: mimeType,
				Kind:     "screenshot",
				Data:     data,
			})
			if err != nil {
				return "", err
			}
			return stored.Ref, nil
		},
		AttachImage: func(sessionID, mediaID string) {
			_ = media.AttachPending(context.Background(), dto.PendingImage{
				Ref:      mediaID,
				Label:    "browser_snapshot",
				MimeType: "image/jpeg",
			})
		},
	}).Register()
}

func newBrowserActionInvokeHandler(mgr *browser.Manager, dataRoot string) func(ctx context.Context, raw json.RawMessage) (any, error) {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var params contracthub.BrowserActionParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		switch params.Action {
		case contracthub.BrowserActionProjection:
			sid := strings.TrimSpace(params.SessionID)
			if frame, ok := mgr.Projection().Latest(sid); ok {
				return contracthub.BrowserActionResult{Frame: &frame}, nil
			}
			return contracthub.BrowserActionResult{
				Frame: &dto.BrowserProjectionFrame{SessionID: sid, State: dto.BrowserIdle},
			}, nil
		case contracthub.BrowserActionTabs:
			return contracthub.BrowserActionResult{Tabs: mgr.ListTabs()}, nil
		case contracthub.BrowserActionFocus:
			if err := mgr.FocusWindow(ctx, strings.TrimSpace(params.TabID)); err != nil {
				return nil, err
			}
			return contracthub.BrowserActionResult{}, nil
		case contracthub.BrowserActionHandoff:
			dec := browser.HandoffAbort
			if strings.EqualFold(strings.TrimSpace(params.Decision), string(browser.HandoffResume)) {
				dec = browser.HandoffResume
			}
			if err := mgr.Handoff().Resolve(strings.TrimSpace(params.RequestID), dec); err != nil {
				return nil, err
			}
			return contracthub.BrowserActionResult{}, nil
		case contracthub.BrowserActionResetProfile:
			if err := mgr.ResetProfile(); err != nil {
				return nil, err
			}
			return contracthub.BrowserActionResult{}, nil
		case contracthub.BrowserActionUserInput:
			if params.Input == nil {
				return nil, errors.New("browser.action(user_input): 缺少 input")
			}
			roots := []string{dataRoot, filepath.Join(dataRoot, "sessions")}
			wsURL, err := browser.ResolveDevToolsWSURL(roots...)
			if err != nil {
				return nil, err
			}
			frame, err := browser.DispatchUserInput(ctx, wsURL, *params.Input)
			if err != nil {
				return nil, err
			}
			return contracthub.BrowserActionResult{Frame: &frame}, nil
		default:
			return nil, errors.New("未知的 browser.action 类型")
		}
	}
}

func browserUseEnabledFromEnv() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SEELEX_BROWSER_USE"))) {
	case "0", "off", "false", "no":
		return false
	default:
		return true
	}
}
