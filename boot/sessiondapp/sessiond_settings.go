package sessiondapp

import (
	"context"
	"encoding/json"
	"fmt"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// SessionSettingsInvocations exposes the versioned settings delta consumer.
func SessionSettingsInvocations(assembly *SessionAssembly) map[string]InvokeHandler {
	if assembly == nil || assembly.Application == nil {
		return nil
	}
	return map[string]InvokeHandler{
		apphub.UnitMethodSettingsApply: func(_ context.Context, raw json.RawMessage) (any, error) {
			var delta dto.SettingsDelta
			if err := json.Unmarshal(raw, &delta); err != nil {
				return nil, err
			}
			if err := assembly.Application.ApplySettingsDelta(delta); err != nil {
				return nil, err
			}
			version, values := assembly.Application.SettingsSnapshot()
			return dto.SettingsSnapshot{Version: version, Values: values}, nil
		},
		apphub.UnitMethodSettingsSnapshot: func(_ context.Context, raw json.RawMessage) (any, error) {
			var snapshot dto.SettingsSnapshot
			if err := json.Unmarshal(raw, &snapshot); err != nil {
				return nil, err
			}
			if !assembly.Application.ApplySettingsSnapshot(snapshot.Version, snapshot.Values) {
				return nil, fmt.Errorf("settings: snapshot version=%d was rejected", snapshot.Version)
			}
			version, values := assembly.Application.SettingsSnapshot()
			return dto.SettingsSnapshot{Version: version, Values: values}, nil
		},
	}
}
