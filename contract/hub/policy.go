package hub

import (
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

const (
	PolicyOpFullAccess           = "switch.full_access"
	PolicyOpSetPermissionProfile = "switch.permission_profile"
	PolicyOpSetAllowDesktop      = "switch.allow_desktop"
	// PolicyOpSetAllowNet 切会话级「允许联网」开关（默认关）。它是**新增** op：
	// 旧驱动不发它；旧板收到会显式回 unknown policy op，不会静默当成切换。
	PolicyOpSetAllowNet             = "switch.allow_net"
	PolicyOpEffort                  = "switch.effort"
	PolicyOpReasoningEffort         = "switch.reasoning_effort"
	PolicyOpLoopLimit               = "switch.loop_limit"
	PolicyOpSetSessionReleaseWindow = "switch.set_session_release_window"
	PolicyOpSessionReleaseWindow    = "switch.session_release_window"
	PolicyOpPlugin                  = "switch.plugin"
	// PolicyOpPluginsReload 重新扫描插件根并把差异事务式应用（GUI「插件 Skill」页
	// 刷新键的落点；与 agent 的 plugins_reload 工具**同一实现**）。它是
	// switch.plugin 的同级写 op：**只加不删**，旧驱动不发它，行为与 v31 逐字一致；
	// 旧板收到这个 op 会显式回 unknown policy op，不会静默当成切换。
	PolicyOpPluginsReload = "plugins.reload"
	// PolicyOpPluginDocument 按需读取插件的 plugin.md、README.md 或 Skill 的 SKILL.md。
	PolicyOpPluginDocument = "plugins.document"
	PolicyOpRoleAccount    = "role.account"
	PolicyOpSetRoleAccount = "role.set_account"
	// PolicyOpEffectivePermissionProfile 是只读生效模式查询（v28）。
	//
	// 权限 v2 S4a 是**破坏性替换**（已删除旧 op）：`switch.permission_tier` /
	// `session.effective_permission_tier` 已从契约表消失，旧驱动发旧 op 会在这里
	// 得到 unknown policy op，而不是被静默折算成 confirm。
	PolicyOpEffectivePermissionProfile = "session.effective_permission_profile"
)

// PolicyParams is the grouped lift-and-shift request for the existing
// Switches and RoleSettings methods.
type PolicyParams struct {
	SessionID   string `json:"session_id"`
	Op          string `json:"op"`
	Role        string `json:"role,omitempty"`
	Plugin      string `json:"plugin,omitempty"`
	DocKind     string `json:"doc_kind,omitempty"`
	Skill       string `json:"skill,omitempty"`
	StringValue string `json:"string_value,omitempty"`
	IntValue    int    `json:"int_value,omitempty"`
	BoolValue   bool   `json:"bool_value,omitempty"`
}

func (p PolicyParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: policy operation requires session_id")
	}
	switch strings.TrimSpace(p.Op) {
	case PolicyOpFullAccess, PolicyOpSetPermissionProfile, PolicyOpSetAllowDesktop,
		PolicyOpSetAllowNet,
		PolicyOpEffort, PolicyOpReasoningEffort,
		PolicyOpLoopLimit, PolicyOpSetSessionReleaseWindow, PolicyOpSessionReleaseWindow,
		PolicyOpPlugin, PolicyOpPluginsReload, PolicyOpPluginDocument, PolicyOpRoleAccount, PolicyOpSetRoleAccount,
		PolicyOpEffectivePermissionProfile:
	default:
		return fmt.Errorf("hub: unknown policy op %q", p.Op)
	}
	if strings.HasPrefix(p.Op, "role.") && strings.TrimSpace(p.Role) == "" {
		return fmt.Errorf("hub: policy role op requires role")
	}
	return nil
}

type PolicyResult struct {
	BoolValue   *bool  `json:"bool_value,omitempty"`
	StringValue string `json:"string_value,omitempty"`
	// FoldedFrom 非空表示写侧收到的是旧档位值且已折算：它是原值，StringValue 是
	// 真正生效的四模式 id（回执据此如实报告折算）。
	FoldedFrom   string `json:"folded_from,omitempty"`
	IntValue     int    `json:"int_value,omitempty"`
	Account      string `json:"account,omitempty"`
	AccountSet   *bool  `json:"account_set,omitempty"`
	AllowDesktop *bool  `json:"allow_desktop,omitempty"`
	// AllowNet 是「允许联网」开关的生效值回执（缺字段 = 没回执，调用方显式报错）。
	AllowNet        *bool               `json:"allow_net,omitempty"`
	SettingsVersion uint64              `json:"settings_version,omitempty"`
	SettingsError   string              `json:"settings_error,omitempty"`
	PluginDocument  *dto.PluginDocument `json:"plugin_document,omitempty"`
}

type PolicyChangedPayload struct {
	SessionID string `json:"session_id"`
	Op        string `json:"op"`
	Scope     string `json:"scope,omitempty"`
	ScopeID   string `json:"scope_id,omitempty"`
	Version   uint64 `json:"version,omitempty"`
}
