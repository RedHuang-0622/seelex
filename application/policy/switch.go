package policy

import (
	"context"
	"errors"
	"fmt"
	"strings"

	view_state "github.com/RedHuang-0622/seelex/application/session/viewstate"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
)

// SwitchDeps supplies policy, effort, plugin and projection callbacks.
type SwitchDeps struct {
	ActivateSkill func(name string) (model.SkillInfo, error)
	// ActivateSkillScoped activates a skill from a role's assembled plugin set
	// (empty plugins = same as ActivateSkill / active plugin).
	ActivateSkillScoped  func(name string, plugins []string) (model.SkillInfo, error)
	SetReasoningEffort   func(effort string) error
	SetLoopLimit         func(limit int) error
	SetReleaseWindow     func(window int) (int, error)
	ReleaseWindow        func() int
	CurrentViewSessionID func() string
	// PersistProfile / PersistAllowDesktop / PersistAllowNet 写会话级设置（先落盘）。
	PersistProfile        func(sessionID, profile string) error
	PersistAllowDesktop   func(sessionID string, allow bool) error
	PersistAllowNet       func(sessionID string, allow bool) error
	SetUnitProfile        func(sessionID, profile string)
	SetUnitAllowDesktop   func(sessionID string, allow bool)
	SetUnitAllowNet       func(sessionID string, allow bool)
	SetApprovalAuto       func(sessionID string, full bool)
	SetRuntimeProfile     func(sessionID, profile string) error
	SetRuntimeDesktop     func(sessionID string, allow bool) error
	SetRuntimeAllowNet    func(sessionID string, allow bool) error
	EffectiveProfile      func(sessionID string) string
	EffectiveAllowDesktop func(sessionID string) bool
	EffectiveAllowNet     func(sessionID string) bool
	ResolveApprovals      func(sessionID string)
	PublishProfile        func(sessionID, effective string, allowDesktop, allowNet bool)
	// LegacyProfile 把旧档位值折成四模式（装配处注入唯一实现
	// backend/limit/policy.ProfileForLegacyTier）。nil = 不接受旧值。
	LegacyProfile       func(raw string) (string, bool)
	EnsureViewIdle      func(label string) (string, error)
	CycleEffort         func() (string, error)
	ApplyEffort         func(level string) error
	SyncReasoningEffort func(level string) int
	CurrentEffort       func() string
	RenderPrompt        func() string
	SetSystemPrompt     func(sessionID, prompt string)
	CommitEffort        func(sessionID, effort, reasoning string, loop int)
	AnyChatRunning      func() bool
	ActivatePlugin      func(ctx context.Context, name string) error
	DeactivatePlugin    func(ctx context.Context) error
	// ReloadPlugins 重扫插件根（可选）：nil = 宿主不支持，ReloadPlugins 用例显式报错。
	ReloadPlugins func(ctx context.Context) error
	// ReadPluginDocument 按需读取插件的 plugin.md、README.md 或 Skill 的 SKILL.md（可选）。
	ReadPluginDocument    func(ctx context.Context, pluginName, kind, skillName string) (dto.PluginDocument, error)
	ClearHistory          func()
	ResetPrompt           func(text string)
	CurrentPlugin         func() (model.PluginInfo, bool)
	ReapplyEffort         func()
	SetPluginSystemPrompt func(prompt string)
	// BuildSystemPrompt / ReapplySessionPrompt 是模型侧回合内切换插件（SwitchPluginInTurn）
	// 的提示词刷新两格：前者按新激活插件重建 promptStack 的 base 段（identity /
	// instructions / 技能目录）；后者把指定会话此刻该有的完整合成重新下发给引擎。
	BuildSystemPrompt    func()
	ReapplySessionPrompt func(sessionID string) string
	ResetConversation    func(message string)
	CollectProjection    func(ctx context.Context) view_state.RuntimeStateProjection
	CommitProjection     func(ctx context.Context, projection view_state.RuntimeStateProjection)
}

// SwitchApplication owns low-risk policy/session switches.
type SwitchApplication struct {
	deps SwitchDeps
}

// NewSwitch constructs the policy switching application.
func NewSwitch(deps SwitchDeps) *SwitchApplication {
	return &SwitchApplication{deps: deps}
}

// ActivateSkill activates one Skill.
func (application *SwitchApplication) ActivateSkill(name string) (model.SkillInfo, error) {
	if application == nil {
		return model.SkillInfo{}, errors.New("service is not initialized")
	}
	return application.deps.ActivateSkill(name)
}

// ActivateSkillScoped activates one Skill from the role's assembled plugin set.
// Empty plugins falls back to the active-plugin ActivateSkill path (main agent).
func (application *SwitchApplication) ActivateSkillScoped(name string, plugins []string) (model.SkillInfo, error) {
	if application == nil {
		return model.SkillInfo{}, errors.New("service is not initialized")
	}
	if len(plugins) == 0 {
		return application.ActivateSkill(name)
	}
	if application.deps.ActivateSkillScoped == nil {
		return model.SkillInfo{}, errors.New("scoped skill activation is not assembled")
	}
	return application.deps.ActivateSkillScoped(name, plugins)
}

// SetReasoningEffort changes the reasoning effort.
func (application *SwitchApplication) SetReasoningEffort(effort string) error {
	return application.deps.SetReasoningEffort(effort)
}

// SetLoopLimit changes the loop limit.
func (application *SwitchApplication) SetLoopLimit(limit int) error {
	return application.deps.SetLoopLimit(limit)
}

// SetSessionReleaseWindow changes the session release window.
func (application *SwitchApplication) SetSessionReleaseWindow(window int) (int, error) {
	return application.deps.SetReleaseWindow(window)
}

// SessionReleaseWindow reads the session release window.
func (application *SwitchApplication) SessionReleaseWindow() int {
	return application.deps.ReleaseWindow()
}

// SetFullAccess maps full-access state to the permission profile: on → full,
// off → confirm.
//
// 它**不自动打开「允许操作电脑」**：完全访问只管判定旋钮（沙箱 × 审批），
// 能否操控电脑是同一会话上的独立收窄开关（默认关）。
//
// 它写盘（持久化模式 + 运行时模式 + 审批自动位），因此**真的会失败**：失败不再被
// 压成 `false`（那让"没生效"与"生效为关"变成同一件事），而是原样上报。
func (application *SwitchApplication) SetFullAccess(on bool) (bool, error) {
	if application == nil {
		return false, errors.New("policy: nil service")
	}
	effective, _, err := application.SetPermissionProfile(dto.PermissionProfileFromFullAccess(on))
	if err != nil {
		return false, err
	}
	return dto.PermissionProfileIsFullAccess(effective), nil
}

// SetPermissionProfile persists and applies one permission profile to the view
// session. It accepts the four profile ids and legacy tier names; the second
// return value is the raw legacy value that was folded ("" = the input was
// already a profile).
func (application *SwitchApplication) SetPermissionProfile(value string) (string, string, error) {
	if application == nil {
		return "", "", errors.New("permission profile: nil service")
	}
	if application.deps.CurrentViewSessionID == nil {
		return "", "", errors.New("permission profile: current view session is unavailable")
	}
	return application.SetPermissionProfileFor(application.deps.CurrentViewSessionID(), value)
}

// SetPermissionProfileFor persists and applies one permission profile to an
// explicit session. Split hosts use this form because their application view has
// not necessarily activated the routed session yet.
//
// 语义（权限 v2 M3）：
//   - 四模式 id 原样接受；
//   - 旧档位值（manual/edit/auto/full）经装配处注入的映射折成模式，并在第二个
//     返回值里报出被折算的原值——回执要能告诉用户"你给的 auto 已按 auto_high 生效"；
//   - 未知值显式失败（写入侧绝不静默落到 full）。
func (application *SwitchApplication) SetPermissionProfileFor(sessionID, value string) (string, string, error) {
	if application == nil {
		return "", "", errors.New("permission profile: nil service")
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return "", "", errors.New("permission profile: session_id is required")
	}
	normalized, foldedFrom, err := application.normalizeProfileInput(value)
	if err != nil {
		return "", "", err
	}
	if err := application.deps.PersistProfile(sessionID, normalized); err != nil {
		return "", "", err
	}
	application.deps.SetUnitProfile(sessionID, normalized)
	full := dto.PermissionProfileIsFullAccess(normalized)
	application.deps.SetApprovalAuto(sessionID, full)
	if err := application.deps.SetRuntimeProfile(sessionID, normalized); err != nil {
		return "", "", err
	}
	effective := application.deps.EffectiveProfile(sessionID)
	if effective == string(dto.PermissionProfileFull) {
		application.deps.ResolveApprovals(sessionID)
	}
	application.deps.PublishProfile(sessionID, effective, application.effectiveAllowDesktop(sessionID), application.effectiveAllowNet(sessionID))
	return effective, foldedFrom, nil
}

// SetAllowDesktop 切视图会话的「允许操作电脑」收窄开关并返回**真正生效**的值。
//
// 它不是第五个模式：关掉时宿主在 Judge 之外把 Desktop 效果的调用直接拒绝
// （见 backend/tool/registry 的 desktopDeny）。
func (application *SwitchApplication) SetAllowDesktop(on bool) (bool, error) {
	if application == nil {
		return false, errors.New("allow desktop: nil service")
	}
	if application.deps.CurrentViewSessionID == nil {
		return false, errors.New("allow desktop: current view session is unavailable")
	}
	return application.SetAllowDesktopFor(application.deps.CurrentViewSessionID(), on)
}

// SetAllowDesktopFor 设置指定会话的「允许操作电脑」开关。
func (application *SwitchApplication) SetAllowDesktopFor(sessionID string, on bool) (bool, error) {
	if application == nil {
		return false, errors.New("allow desktop: nil service")
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return false, errors.New("allow desktop: session_id is required")
	}
	if err := application.deps.PersistAllowDesktop(sessionID, on); err != nil {
		return false, err
	}
	application.deps.SetUnitAllowDesktop(sessionID, on)
	if err := application.deps.SetRuntimeDesktop(sessionID, on); err != nil {
		return false, err
	}
	application.deps.PublishProfile(sessionID, application.deps.EffectiveProfile(sessionID), on, application.effectiveAllowNet(sessionID))
	return on, nil
}

// SetAllowNet 切视图会话的「允许联网」开关并返回**真正生效**的值。
//
// 它不是第五个模式：开关只决定 workspace_write 档的沙箱效果表是否含 Net
// （上游 defaultpolicy 是唯一效果表）。plan 档（read_only）永不可联网、full 档
// 恒可联网——这两种情形开关没有实际作用，界面如实说明即可。
func (application *SwitchApplication) SetAllowNet(on bool) (bool, error) {
	if application == nil {
		return false, errors.New("allow net: nil service")
	}
	if application.deps.CurrentViewSessionID == nil {
		return false, errors.New("allow net: current view session is unavailable")
	}
	return application.SetAllowNetFor(application.deps.CurrentViewSessionID(), on)
}

// SetAllowNetFor 设置指定会话的「允许联网」开关。
func (application *SwitchApplication) SetAllowNetFor(sessionID string, on bool) (bool, error) {
	if application == nil {
		return false, errors.New("allow net: nil service")
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return false, errors.New("allow net: session_id is required")
	}
	if err := application.deps.PersistAllowNet(sessionID, on); err != nil {
		return false, err
	}
	application.deps.SetUnitAllowNet(sessionID, on)
	if err := application.deps.SetRuntimeAllowNet(sessionID, on); err != nil {
		return false, err
	}
	application.deps.PublishProfile(sessionID, application.deps.EffectiveProfile(sessionID), application.effectiveAllowDesktop(sessionID), on)
	return on, nil
}

// EffectivePermissionProfile returns the effective session profile, including the
// process-default fallback when the session has no explicit choice.
func (application *SwitchApplication) EffectivePermissionProfile(sessionID string) string {
	if application == nil || application.deps.EffectiveProfile == nil {
		return ""
	}
	return application.deps.EffectiveProfile(strings.TrimSpace(sessionID))
}

// normalizeProfileInput 把用户输入折成四模式 id。
//
// 判据只有一处：四模式词表在 contract/dto；旧档位的映射在装配处注入（唯一实现
// backend/limit/policy.ProfileForLegacyTier）。本函数只决定"先认模式、再问映射"，
// 不复制任何映射表。
func (application *SwitchApplication) normalizeProfileInput(value string) (profile string, foldedFrom string, err error) {
	trimmed := strings.ToLower(strings.TrimSpace(value))
	if trimmed == "" {
		return "", "", &dto.PermissionProfileError{Profile: value}
	}
	if dto.ValidPermissionProfile(trimmed) {
		return trimmed, "", nil
	}
	if application.deps.LegacyProfile != nil {
		if mapped, ok := application.deps.LegacyProfile(trimmed); ok && dto.ValidPermissionProfile(mapped) {
			return mapped, trimmed, nil
		}
	}
	return "", "", &dto.PermissionProfileError{Profile: value}
}

// effectiveAllowDesktop 读当前生效的桌面开关（快照发布用；读面缺失 = false）。
func (application *SwitchApplication) effectiveAllowDesktop(sessionID string) bool {
	if application.deps.EffectiveAllowDesktop == nil {
		return false
	}
	return application.deps.EffectiveAllowDesktop(sessionID)
}

// effectiveAllowNet 读当前生效的联网开关（快照发布用；读面缺失 = false）。
func (application *SwitchApplication) effectiveAllowNet(sessionID string) bool {
	if application.deps.EffectiveAllowNet == nil {
		return false
	}
	return application.deps.EffectiveAllowNet(sessionID)
}

// SwitchEffort applies a selected or cycled effort level.
func (application *SwitchApplication) SwitchEffort(level string) error {
	sessionID, err := application.deps.EnsureViewIdle("切换 Effort")
	if err != nil {
		return err
	}
	if level == "" || level == "cycle" {
		level, err = application.deps.CycleEffort()
		if err != nil {
			return err
		}
	}
	if err := application.deps.ApplyEffort(level); err != nil {
		return err
	}
	currentEffort := application.deps.CurrentEffort()
	application.deps.SyncReasoningEffort(currentEffort)
	application.deps.SetSystemPrompt(sessionID, application.deps.RenderPrompt())
	application.deps.CommitEffort(sessionID, currentEffort, "", 0)
	return nil
}

// SwitchPlugin activates/deactivates one process plugin and rebuilds history.
func (application *SwitchApplication) SwitchPlugin(ctx context.Context, name string) error {
	if application.deps.AnyChatRunning() {
		return errors.New("有会话正在运行：插件切换会重建进程级提示与历史，请等待全部会话空闲后再切换")
	}
	if name == "off" || name == "none" || name == "" {
		if err := application.deps.DeactivatePlugin(ctx); err != nil {
			return fmt.Errorf("deactivate plugin: %w", err)
		}
		application.deps.ClearHistory()
		application.deps.ResetPrompt("")
		application.deps.SetPluginSystemPrompt("")
		application.deps.ReapplyEffort()
		application.deps.ResetConversation("已停用插件")
	} else {
		if err := application.deps.ActivatePlugin(ctx, name); err != nil {
			return fmt.Errorf("activate plugin: %w", err)
		}
		application.deps.ClearHistory()
		if current, ok := application.deps.CurrentPlugin(); ok {
			application.deps.ResetPrompt(strings.TrimSpace(current.Prompt))
		}
		application.deps.ReapplyEffort()
		application.deps.SetPluginSystemPrompt(application.deps.RenderPrompt())
		application.deps.ResetConversation("已切换到 " + name + " 插件")
	}
	projection := application.deps.CollectProjection(ctx)
	application.deps.CommitProjection(ctx, projection)
	return nil
}

// SwitchPluginInTurn 是主代理在回合内经 switch_plugin 工具切换插件的用例。
//
// 与用户 # 路径 SwitchPlugin 的差别：调用者正在回合里（不要求空闲）、不清历史、不
// 重置对话；只做能力面切换本身 + 让下一份请求的 system 立刻成为新插件的完整合成
// （identity + 新插件 base + instructions + 新插件技能目录）。模型侧切换的唯一实现
// 落在这里：工具 handler 不直写 plugin.md 原文（2026-12-19 缺陷 D5）。
func (application *SwitchApplication) SwitchPluginInTurn(ctx context.Context, sessionID, name string) error {
	if application == nil {
		return errors.New("service is not initialized")
	}
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "off" || name == "none" || name == "" {
		if err := application.deps.DeactivatePlugin(ctx); err != nil {
			return fmt.Errorf("deactivate plugin: %w", err)
		}
	} else {
		if err := application.deps.ActivatePlugin(ctx, name); err != nil {
			return fmt.Errorf("activate plugin: %w", err)
		}
	}
	if application.deps.BuildSystemPrompt != nil {
		application.deps.BuildSystemPrompt()
	}
	if application.deps.ReapplySessionPrompt != nil {
		application.deps.ReapplySessionPrompt(strings.TrimSpace(sessionID))
	}
	return nil
}

// ReloadPlugins 重新扫描插件根并把差异事务式应用（GUI「插件 Skill」页刷新键，
// 与 agent 的 plugins_reload 工具同一实现）。它**不重建历史、不切当前插件**：
// 已激活插件被修改时由装载器先停用再按新定义重激活；随后重取一次运行态投影，
// 让插件清单/来源读数在下一次快照里就是磁盘事实。
func (application *SwitchApplication) ReloadPlugins(ctx context.Context) error {
	if application == nil {
		return errors.New("service is not initialized")
	}
	if application.deps.ReloadPlugins == nil {
		return errors.New("插件重扫未装配：该宿主没有提供插件目录重扫能力")
	}
	if err := application.deps.ReloadPlugins(ctx); err != nil {
		return fmt.Errorf("reload plugins: %w", err)
	}
	if application.deps.CollectProjection != nil && application.deps.CommitProjection != nil {
		projection := application.deps.CollectProjection(ctx)
		application.deps.CommitProjection(ctx, projection)
	}
	return nil
}

// ReadPluginDocument 按需读取插件的 plugin.md、README.md 或 Skill 的 SKILL.md。
func (application *SwitchApplication) ReadPluginDocument(ctx context.Context, pluginName, kind, skillName string) (dto.PluginDocument, error) {
	if application == nil {
		return dto.PluginDocument{}, errors.New("service is not initialized")
	}
	if application.deps.ReadPluginDocument == nil {
		return dto.PluginDocument{}, errors.New("插件文档读取未装配：该宿主没有提供插件文档只读能力")
	}
	return application.deps.ReadPluginDocument(ctx, pluginName, kind, skillName)
}
