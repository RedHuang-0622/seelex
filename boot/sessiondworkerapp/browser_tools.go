package sessiondworkerapp

import (
	"context"
	"os"
	"strings"

	"github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/backend/limit/overlay"
	"github.com/RedHuang-0622/seelex/backend/tool/browser"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/contract/dto"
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

func browserUseEnabledFromEnv() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SEELEX_BROWSER_USE"))) {
	case "0", "off", "false", "no":
		return false
	default:
		return true
	}
}
