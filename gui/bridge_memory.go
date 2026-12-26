package gui

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func (bridge *Bridge) runtimeLimitsDataRoot() string {
	if bridge == nil {
		return ""
	}
	if p := strings.TrimSpace(bridge.appearancePath); p != "" {
		return filepath.Dir(p)
	}
	if p := strings.TrimSpace(bridge.iconPreferencesPath); p != "" {
		return filepath.Dir(p)
	}
	return ""
}

// MemoryConsolidationSettings 返回异步记忆收敛（Memory v2）当前生效配置。
// 具体读取覆盖层与内存 active limits 的实现经 Dependencies.MemoryConsolidation 注入。
func (bridge *Bridge) MemoryConsolidationSettings() (dto.MemoryConsolidationConfig, error) {
	if bridge == nil || bridge.deps.MemoryConsolidation == nil {
		return dto.MemoryConsolidationConfig{}, errors.New("gui: memory consolidation settings port is not wired")
	}
	return bridge.deps.MemoryConsolidation.MemoryConsolidationSettings(bridge.runtimeLimitsDataRoot())
}

// SetMemoryConsolidationEnabled 在设置页切换异步记忆收敛（Memory v2）开关。
// 遵循“先写盘再改内存”纪律（由注入的 MemoryConsolidationPort 实现）。
func (bridge *Bridge) SetMemoryConsolidationEnabled(enabled bool) (dto.MemoryConsolidationConfig, error) {
	if bridge == nil || bridge.deps.MemoryConsolidation == nil {
		return dto.MemoryConsolidationConfig{}, errors.New("gui: memory consolidation settings port is not wired")
	}
	return bridge.deps.MemoryConsolidation.SetMemoryConsolidationEnabled(bridge.runtimeLimitsDataRoot(), enabled)
}

// NotifyComposerActivity 上报前端输入框活跃心跳（15s 节流），供 Memory v2 空闲收敛推迟触发。
// 未接线或 sessionID 为空时安全 no-op（返回 nil），满足 Wails 返回值个数约束（≤2）。
func (bridge *Bridge) NotifyComposerActivity(sessionID string) error {
	if bridge == nil || bridge.deps.ComposerActivity == nil {
		return nil
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil
	}
	return bridge.deps.ComposerActivity.NotifyComposerActivity(bridge.requestContext(), sid)
}
