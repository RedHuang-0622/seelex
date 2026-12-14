package sessiondworkerapp

import (
	"os"
	"strings"

	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/backend/limit/overlay"
	bridgecomputer "github.com/RedHuang-0622/seelex/backend/tool/computer"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// computerUseEnv 是 computer use 工具族的开关：缺省开（支持桌面的平台），
// `0/off/false/no` 关闭（无头/CI 或不希望模型碰桌面时用）。
const computerUseEnv = "SEELEX_COMPUTER_USE"

// registerComputerTools 在工程会话宿主（seelex-sessiond）装配 computer use 工具族。
// 该能力于 M4-1 从 assemble.Runtime 下沉到工程入口（2026-12-11 归位本包），使
// dot-sessiond 链接闭包完全不含 backend/tool/computer。
func registerComputerTools(r *assemble.Runtime, dataRoot string, table shared.RoleAssembly) {
	if r == nil || !table.RegisterBuiltinTools || !bridgecomputer.Supported() || !computerUseEnabledForRoot(dataRoot) {
		return
	}
	if err := bridgecomputer.Prepare(); err != nil {
		return
	}
	media := r.ComposerMedia()
	if media == nil {
		return
	}
	bridgecomputer.NewTools(bridgecomputer.Deps{
		RegisterTool: r.RegisterTool,
		StoreMedia:   media.StoreMedia,
		AttachImage:  media.AttachPending,
	}).Register()
}

func computerUseEnabledForRoot(dataRoot string) bool {
	ovPath := ""
	if strings.TrimSpace(dataRoot) != "" {
		ovPath = overlay.Path(dataRoot)
	}
	return overlay.ResolveCapabilityEnabled(overlay.Read(ovPath), dto.ToolCapabilityComputerUse, true).Effective
}

func computerUseEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(computerUseEnv))) {
	case "0", "off", "false", "no":
		return false
	default:
		return true
	}
}
