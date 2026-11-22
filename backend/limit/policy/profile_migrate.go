package policy

// profile_migrate.go —— 旧权限档位 → 上游四模式的**唯一映射实现**。
//
// 权限 v2 M3 起档位（tier）不再是产品面：四模式（profile）是唯一词表，旧档位只是
// 历史持久化键（会话元数据 `permission_tier`、旧定时任务记录、旧插件 preset）。
// 映射本身只在这里实现一次，两处消费方共用：
//   - 会话设置的读面：assembly 把本函数注入 kernel/limit/profile 的 `MapLegacy`；
//   - 判定兜底：registry.PermissionGate.modeFor 在未注入模式读面时直接调用。
//
// 映射口径逐字来自上游 `defaultpolicy.MigrateLegacyTier`：
// manual→confirm / edit,auto→auto_high / full→full；未知值不给默认（ok=false），
// 由调用方 fail-closed 到 confirm。

import (
	"strings"

	"github.com/RedHuang-0622/Seele/tools/permission/defaultpolicy"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// ProfileForLegacyTier 把旧档位名折成四模式 id。ok=false 表示空值/未知值。
func ProfileForLegacyTier(tier string) (string, bool) {
	mode, err := defaultpolicy.MigrateLegacyTier(tier)
	if err != nil {
		return "", false
	}
	return string(mode), true
}

// ProfileForLegacyTierMode 把旧档位名折成上游 Mode（判定层直接用它构造 Preset）。
// 未知值 fail-closed 到 ModeConfirm——拿不到用户选过的档时绝不放宽。
func ProfileForLegacyTierMode(tier string) defaultpolicy.Mode {
	mode, err := defaultpolicy.MigrateLegacyTier(tier)
	if err != nil {
		return defaultpolicy.ModeConfirm
	}
	return mode
}

// ProfileValueMode 把**存储值**（四模式 id 或旧档位名）折成上游 Mode：
// 四模式原样、旧档位经 ProfileForLegacyTierMode、未知/空 fail-closed 到 confirm。
//
// 判定门在未注入模式读面时用它读自己的会话槽（槽里可能是旧持久化值）。
func ProfileValueMode(value string) defaultpolicy.Mode {
	trimmed := strings.ToLower(strings.TrimSpace(value))
	if dto.ValidPermissionProfile(trimmed) {
		return defaultpolicy.Mode(trimmed)
	}
	return ProfileForLegacyTierMode(trimmed)
}

// ResolveProfileValue 把一个持久化/用户输入值折成四模式 id：
//   - 空 → confirm（fail-closed 的最保守一档）；
//   - 已是四模式 id → 原样（小写、去空白）；
//   - 旧档位名 → 经 ProfileForLegacyTier 折算；
//   - 其它 → ok=false（调用方显式报错，绝不静默落到任何一档）。
//
// 这是"先认模式、再问旧档位映射"这条判据的唯一实现；startup / schedule 直接用，
// application 侧经注入的 LegacyProfile 走同一份映射（应用层不 import backend）。
func ResolveProfileValue(raw string) (profile string, ok bool) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return string(dto.PermissionProfileConfirm), true
	}
	if dto.ValidPermissionProfile(trimmed) {
		return trimmed, true
	}
	return ProfileForLegacyTier(trimmed)
}
