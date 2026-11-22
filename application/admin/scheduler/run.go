package scheduler

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// RunDeps supplies session unit, profile, run-param and plugin assembly callbacks.
type RunDeps struct {
	EnsureSessionUnit func(sessionID string)
	// PersistProfile / ApplyStoredProfile 落会话级权限模式（桌面开关不随定时任务改）。
	PersistProfile     func(sessionID, profile string) error
	ApplyStoredProfile func(sessionID, profile string)
	// LegacyProfile 把旧定时任务记录的档位值折成四模式（装配处注入唯一实现；
	// nil = 只接受四模式 id）。第二个返回值 false = 未知值。
	LegacyProfile      func(raw string) (string, bool)
	SetLoopLimit       func(sessionID string, limit int) error
	BorrowReasoning    func(sessionID, effort string)
	WithPluginAssembly func(context.Context, []string) (context.Context, error)
}

// RunApplication owns pre-submit session assembly.
type RunApplication struct {
	deps RunDeps
}

// NewRun constructs the scheduled-run application.
func NewRun(deps RunDeps) *RunApplication {
	return &RunApplication{deps: deps}
}

// AssembleScheduledRun applies permission profile, run parameters and plugins to a
// target session context.
//
// 默认不再全权：任务没声明模式时落 confirm（后台没人能点审批，"没人可问"不等于
// "全放行"）。旧记录只有 permission_tier 时按同一映射读成模式。
func (application *RunApplication) AssembleScheduledRun(ctx context.Context, sessionID string, task dto.ScheduledTaskSpec) (context.Context, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return ctx, errors.New("会话 ID 不能为空")
	}
	raw := strings.TrimSpace(task.PermissionProfile)
	if raw == "" {
		raw = strings.TrimSpace(task.PermissionTier) // legacy: 仅读时映射
	}
	normalized, err := normalizeScheduledProfile(raw, application.deps.LegacyProfile)
	if err != nil {
		return ctx, err
	}
	application.deps.EnsureSessionUnit(sessionID)
	if err := application.deps.PersistProfile(sessionID, normalized); err != nil {
		return ctx, fmt.Errorf("定时任务装配权限模式失败: %w", err)
	}
	application.deps.ApplyStoredProfile(sessionID, normalized)
	effort, loopLimit := RunParams(task.ReasoningEffort, task.LoopLimit)
	if err := application.deps.SetLoopLimit(sessionID, loopLimit); err != nil {
		return ctx, err
	}
	application.deps.BorrowReasoning(sessionID, effort)
	plugins, err := dto.NormalizePlugins(task.Plugins, 0)
	if err != nil {
		return ctx, err
	}
	if len(plugins) == 0 {
		return ctx, nil
	}
	return application.deps.WithPluginAssembly(ctx, plugins)
}

// normalizeScheduledProfile 把任务声明的模式（或旧档位）折成四模式 id。
//
// 空值 → confirm（默认不再全权）。判据拆成两步：四模式词表在 contract/dto；旧档位
// 映射由装配处注入（唯一实现 backend/limit/policy.ProfileForLegacyTier），本函数不
// 抄第二份映射表。
func normalizeScheduledProfile(raw string, legacy func(string) (string, bool)) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return string(dto.PermissionProfileConfirm), nil
	}
	if dto.ValidPermissionProfile(trimmed) {
		return trimmed, nil
	}
	if legacy != nil {
		if mapped, ok := legacy(trimmed); ok && dto.ValidPermissionProfile(mapped) {
			return mapped, nil
		}
	}
	return "", &dto.PermissionProfileError{Profile: raw}
}
