package assembly

import (
	"encoding/json"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestApplySettingsDeltaRequiresContiguousVersion(t *testing.T) {
	service := &Service{serviceState: &serviceState{}}
	if !service.ApplySettingsSnapshot(2, json.RawMessage(`{"session:s-1":{"effort":"low"}}`)) {
		t.Fatal("snapshot rejected")
	}
	if err := service.ApplySettingsDelta(dto.SettingsDelta{
		Scope: dto.SettingsSession, ScopeID: "s-1", FromVersion: 2, ToVersion: 3,
		Patch: json.RawMessage(`{"effort":"high","loop_limit":9}`),
	}); err != nil {
		t.Fatalf("delta: %v", err)
	}
	if err := service.ApplySettingsDelta(dto.SettingsDelta{
		Scope: dto.SettingsSession, ScopeID: "s-1", FromVersion: 2, ToVersion: 4,
		Patch: json.RawMessage(`{}`),
	}); err == nil {
		t.Fatal("stale/non-contiguous delta accepted")
	}
	version, values := service.SettingsSnapshot()
	if version != 3 || !json.Valid(values) {
		t.Fatalf("settings = %d %s", version, values)
	}
	var scopes map[string]map[string]any
	if err := json.Unmarshal(values, &scopes); err != nil {
		t.Fatal(err)
	}
	if scopes["session:s-1"]["effort"] != "high" || scopes["session:s-1"]["loop_limit"] != float64(9) {
		t.Fatalf("merged session settings = %+v", scopes["session:s-1"])
	}
}
