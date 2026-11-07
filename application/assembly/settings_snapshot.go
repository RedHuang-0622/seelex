package assembly

import (
	"encoding/json"
	"fmt"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/jsonpatch"
)

// ApplySettingsSnapshot replaces the sessiond-local materialized settings
// snapshot. A complete older snapshot is ignored.
func (service *Service) ApplySettingsSnapshot(version uint64, values json.RawMessage) bool {
	if service == nil || service.serviceState == nil {
		return false
	}
	service.settingsMu.Lock()
	defer service.settingsMu.Unlock()
	if version < service.settingsVersion {
		return false
	}
	valuesMap := make(map[string]json.RawMessage)
	if len(values) > 0 && json.Unmarshal(values, &valuesMap) != nil {
		return false
	}
	service.settingsVersion = version
	service.settingsValues = append(service.settingsValues[:0], values...)
	service.settingsScopes = valuesMap
	return true
}

// SettingsSnapshot returns the local materialized settings version and values.
func (service *Service) SettingsSnapshot() (uint64, json.RawMessage) {
	if service == nil || service.serviceState == nil {
		return 0, nil
	}
	service.settingsMu.RLock()
	defer service.settingsMu.RUnlock()
	return service.settingsVersion, append(json.RawMessage(nil), service.settingsValues...)
}

// ApplySettingsDelta applies one monotonic scoped delta. Exact or older
// versions are idempotent; a non-contiguous delta is rejected.
func (service *Service) ApplySettingsDelta(delta dto.SettingsDelta) error {
	if service == nil || service.serviceState == nil {
		return fmt.Errorf("settings: service is nil")
	}
	service.settingsMu.Lock()
	defer service.settingsMu.Unlock()
	if delta.ToVersion <= service.settingsVersion {
		return nil
	}
	if delta.FromVersion != service.settingsVersion {
		return fmt.Errorf("settings: stale delta from=%d current=%d", delta.FromVersion, service.settingsVersion)
	}
	if len(delta.Patch) == 0 || !json.Valid(delta.Patch) {
		return fmt.Errorf("settings: invalid delta patch")
	}
	if service.settingsScopes == nil {
		service.settingsScopes = make(map[string]json.RawMessage)
	}
	key := string(delta.Scope) + ":" + delta.ScopeID
	merged, err := jsonpatch.MergeObject(service.settingsScopes[key], delta.Patch)
	if err != nil {
		return err
	}
	service.settingsScopes[key] = merged
	values, err := json.Marshal(service.settingsScopes)
	if err != nil {
		return err
	}
	service.settingsVersion = delta.ToVersion
	service.settingsValues = values
	return nil
}
