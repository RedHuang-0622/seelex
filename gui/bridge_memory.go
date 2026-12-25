package gui

import (
	"path/filepath"
	"strings"

	"github.com/RedHuang-0622/seelex/backend/limit/overlay"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/kernel/limit"
)

func (bridge *Bridge) runtimeLimitsOverlayPath() string {
	if p := strings.TrimSpace(bridge.appearancePath); p != "" {
		return overlay.Path(filepath.Dir(p))
	}
	if p := strings.TrimSpace(bridge.iconPreferencesPath); p != "" {
		return overlay.Path(filepath.Dir(p))
	}
	return ""
}

// MemoryConsolidationSettings 返回异步记忆收敛（Memory v2）当前生效配置。
// 读取顺序：内存 active limits ← 数据根 runtime-limits.json 覆盖层（若存在）。
func (bridge *Bridge) MemoryConsolidationSettings() (dto.MemoryConsolidationConfig, error) {
	cfg := limit.Get().MemoryConsolidation.ToDTO()
	if ovPath := bridge.runtimeLimitsOverlayPath(); ovPath != "" {
		ov := overlay.Read(ovPath)
		if ov.MemoryConsolidationEnabled != nil {
			cfg.Enabled = *ov.MemoryConsolidationEnabled
			limit.SetMemoryConsolidationEnabled(cfg.Enabled)
		}
	}
	return cfg, nil
}

// SetMemoryConsolidationEnabled 在设置页切换异步记忆收敛（Memory v2）开关。
// 遵循“先写盘再改内存”纪律：若配置了数据根路径且落盘失败，整步不改并返回错误。
func (bridge *Bridge) SetMemoryConsolidationEnabled(enabled bool) (dto.MemoryConsolidationConfig, error) {
	if ovPath := bridge.runtimeLimitsOverlayPath(); ovPath != "" {
		if err := overlay.WriteMemoryConsolidationEnabled(ovPath, enabled); err != nil {
			return dto.MemoryConsolidationConfig{}, err
		}
	}
	limit.SetMemoryConsolidationEnabled(enabled)
	cfg := limit.Get().MemoryConsolidation.ToDTO()
	cfg.Enabled = enabled
	return cfg, nil
}
