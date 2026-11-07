package hub

import (
	"encoding/json"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// UnitMethodSettingsApply is the host.invoke method used to deliver one
// versioned settings delta to the owning sessiond.
const UnitMethodSettingsApply = "settings.apply"

// UnitMethodSettingsSnapshot replaces a lagging sessiond's materialized view
// after a rejected/non-contiguous delta.
const UnitMethodSettingsSnapshot = "settings.snapshot"

// SettingsOwner is the hub-side version source. The concrete implementation is
// assembled outside the transport package; hub/server only invokes this port.
type SettingsOwner interface {
	Snapshot() (dto.SettingsSnapshot, error)
	Commit(scope dto.SettingsScope, scopeID string, patch json.RawMessage) (dto.SettingsDelta, error)
}
