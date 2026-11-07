package hub

import (
	"fmt"
	"strings"
)

const (
	PolicyOpFullAccess               = "switch.full_access"
	PolicyOpSetPermissionTier        = "switch.permission_tier"
	PolicyOpEffort                   = "switch.effort"
	PolicyOpReasoningEffort          = "switch.reasoning_effort"
	PolicyOpLoopLimit                = "switch.loop_limit"
	PolicyOpSetSessionReleaseWindow  = "switch.set_session_release_window"
	PolicyOpSessionReleaseWindow     = "switch.session_release_window"
	PolicyOpPlugin                   = "switch.plugin"
	PolicyOpRolePermissionVector     = "role.permission_vector"
	PolicyOpSetRolePermissionVector  = "role.set_permission_vector"
	PolicyOpRoleDefaultVector        = "role.default_vector"
	PolicyOpSetRoleDefaultVector     = "role.set_default_vector"
	PolicyOpRoleAccount              = "role.account"
	PolicyOpSetRoleAccount           = "role.set_account"
	PolicyOpRoleInheritMainAgent     = "role.inherit_main_agent"
	PolicyOpSetRoleInheritMainAgent  = "role.set_inherit_main_agent"
	PolicyOpRoleSSHUserSpaces        = "role.ssh_user_spaces"
	PolicyOpRoleDefaultSSHUserSpaces = "role.default_ssh_user_spaces"
	PolicyOpSetRoleSSHUserSpaces     = "role.set_ssh_user_spaces"
	PolicyOpSetRoleSessionSSHSpaces  = "role.set_session_ssh_user_spaces"
	PolicyOpEffectivePermissionTier  = "session.effective_permission_tier"
)

// PolicyParams is the grouped lift-and-shift request for the existing
// Switches and RoleSettings methods.
type PolicyParams struct {
	SessionID   string   `json:"session_id"`
	Op          string   `json:"op"`
	Role        string   `json:"role,omitempty"`
	StringValue string   `json:"string_value,omitempty"`
	IntValue    int      `json:"int_value,omitempty"`
	BoolValue   bool     `json:"bool_value,omitempty"`
	Strings     []string `json:"strings,omitempty"`
}

func (p PolicyParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: policy operation requires session_id")
	}
	switch strings.TrimSpace(p.Op) {
	case PolicyOpFullAccess, PolicyOpSetPermissionTier, PolicyOpEffort, PolicyOpReasoningEffort,
		PolicyOpLoopLimit, PolicyOpSetSessionReleaseWindow, PolicyOpSessionReleaseWindow,
		PolicyOpPlugin, PolicyOpRolePermissionVector, PolicyOpSetRolePermissionVector,
		PolicyOpRoleDefaultVector, PolicyOpSetRoleDefaultVector, PolicyOpRoleAccount,
		PolicyOpSetRoleAccount, PolicyOpRoleInheritMainAgent, PolicyOpSetRoleInheritMainAgent,
		PolicyOpRoleSSHUserSpaces, PolicyOpRoleDefaultSSHUserSpaces, PolicyOpSetRoleSSHUserSpaces,
		PolicyOpSetRoleSessionSSHSpaces, PolicyOpEffectivePermissionTier:
	default:
		return fmt.Errorf("hub: unknown policy op %q", p.Op)
	}
	if strings.HasPrefix(p.Op, "role.") && strings.TrimSpace(p.Role) == "" {
		return fmt.Errorf("hub: policy role op requires role")
	}
	return nil
}

// WorkspaceWriteAllowedByTier maps the existing tier ladder to project-write
// capability: manual lacks rw; edit/auto/full include rw.
func WorkspaceWriteAllowedByTier(tier string) bool {
	switch strings.TrimSpace(strings.ToLower(tier)) {
	case "edit", "auto", "full":
		return true
	default:
		return false
	}
}

type PolicyResult struct {
	BoolValue       *bool    `json:"bool_value,omitempty"`
	StringValue     string   `json:"string_value,omitempty"`
	IntValue        int      `json:"int_value,omitempty"`
	Strings         []string `json:"strings,omitempty"`
	Explicit        *bool    `json:"explicit,omitempty"`
	Account         string   `json:"account,omitempty"`
	AccountSet      *bool    `json:"account_set,omitempty"`
	SettingsVersion uint64   `json:"settings_version,omitempty"`
	SettingsError   string   `json:"settings_error,omitempty"`
}

type PolicyChangedPayload struct {
	SessionID string `json:"session_id"`
	Op        string `json:"op"`
	Scope     string `json:"scope,omitempty"`
	ScopeID   string `json:"scope_id,omitempty"`
	Version   uint64 `json:"version,omitempty"`
}
