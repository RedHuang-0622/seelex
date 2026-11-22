package startup

import (
	"fmt"
	"strings"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"

	"github.com/RedHuang-0622/seelex/backend/limit/policy"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

func ParseFrontendMode(value string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(value))
	switch mode {
	case "tui", "gui", "headless", "backend", "im":
		return mode, nil
	default:
		return "", fmt.Errorf("%q，允许值为 tui、gui、headless、backend 或 im", value)
	}
}

// ParsePermissionProfile 解析 -permission 标志为**权限模式 id**（confirm /
// auto_high / plan / full；兼容旧档位值与旧别名 full_access）。
//
// 四模式是唯一产品词表；旧档位（manual/edit/auto/full）只做读时映射——映射本身不在
// 这里实现，而是复用 backend/limit/policy.ProfileForLegacyTier（唯一实现）。
func ParsePermissionProfile(value string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(value))
	if trimmed == "" {
		return string(dto.PermissionProfileConfirm), nil
	}
	if trimmed == string(toolspermission.ModeFullAccess) {
		return string(dto.PermissionProfileFull), nil
	}
	if profile, ok := policy.ResolveProfileValue(trimmed); ok {
		return profile, nil
	}
	return "", fmt.Errorf("%q，允许值为 confirm、auto_high、plan、full（旧档位 manual/edit/auto/full 与别名 full_access 可读并折算）", value)
}
