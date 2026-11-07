package dto

import "encoding/json"

// SettingsScope identifies the lifetime and propagation boundary of a setting.
type SettingsScope string

const (
	SettingsGlobal  SettingsScope = "global"
	SettingsProject SettingsScope = "project"
	SettingsSession SettingsScope = "session"
	SettingsRole    SettingsScope = "role"
)

// SettingsSnapshot is a complete versioned settings view.
type SettingsSnapshot struct {
	Version uint64          `json:"version"`
	Values  json.RawMessage `json:"values"`
}

// SettingsDelta is one monotonic settings update.
type SettingsDelta struct {
	Scope       SettingsScope   `json:"scope"`
	ScopeID     string          `json:"scope_id,omitempty"`
	FromVersion uint64          `json:"from_version"`
	ToVersion   uint64          `json:"to_version"`
	Patch       json.RawMessage `json:"patch"`
}
