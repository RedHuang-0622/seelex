package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/fsretry"
	"github.com/RedHuang-0622/seelex/internal/jsonpatch"
)

// Owner is the hub-side versioned settings source.
type Owner struct {
	mu      sync.RWMutex
	version uint64
	values  map[string]json.RawMessage
	path    string
}

// UnitMethodSettingsApply is the host.invoke unit used to deliver one
// versioned delta to an active sessiond.
const UnitMethodSettingsApply = "settings.apply"

// New constructs an empty settings owner at version zero.
func New() *Owner { return &Owner{values: make(map[string]json.RawMessage)} }

// NewPersistent loads the settings owner from path and persists every committed
// version atomically. Patches never include credentials; only non-secret state
// patches belong in this file.
func NewPersistent(path string) (*Owner, error) {
	owner := &Owner{values: make(map[string]json.RawMessage), path: strings.TrimSpace(path)}
	if owner.path == "" {
		return nil, errors.New("settings: persistent owner needs a path")
	}
	data, err := os.ReadFile(owner.path)
	if err != nil {
		if os.IsNotExist(err) {
			return owner, nil
		}
		return nil, fmt.Errorf("settings: read %s: %w", owner.path, err)
	}
	var persisted persistedOwner
	if err := json.Unmarshal(data, &persisted); err != nil {
		return nil, fmt.Errorf("settings: decode %s: %w", owner.path, err)
	}
	if persisted.Values == nil {
		persisted.Values = make(map[string]json.RawMessage)
	}
	owner.version = persisted.Version
	owner.values = persisted.Values
	return owner, nil
}

// Snapshot returns a complete immutable settings view.
func (owner *Owner) Snapshot() (dto.SettingsSnapshot, error) {
	if owner == nil {
		return dto.SettingsSnapshot{}, errors.New("settings: owner is nil")
	}
	owner.mu.RLock()
	version := owner.version
	values := make(map[string]json.RawMessage, len(owner.values))
	for key, value := range owner.values {
		values[key] = append(json.RawMessage(nil), value...)
	}
	owner.mu.RUnlock()
	raw, err := json.Marshal(values)
	if err != nil {
		return dto.SettingsSnapshot{}, err
	}
	return dto.SettingsSnapshot{Version: version, Values: raw}, nil
}

// Commit applies one scoped patch and increments the global settings version.
func (owner *Owner) Commit(scope dto.SettingsScope, scopeID string, patch json.RawMessage) (dto.SettingsDelta, error) {
	if owner == nil {
		return dto.SettingsDelta{}, errors.New("settings: owner is nil")
	}
	if !validScope(scope) {
		return dto.SettingsDelta{}, fmt.Errorf("settings: unknown scope %q", scope)
	}
	if len(patch) == 0 || !json.Valid(patch) {
		return dto.SettingsDelta{}, errors.New("settings: patch is not valid JSON")
	}
	scopeID = strings.TrimSpace(scopeID)
	if scope != dto.SettingsGlobal && scopeID == "" {
		return dto.SettingsDelta{}, fmt.Errorf("settings: scope %s requires id", scope)
	}
	owner.mu.Lock()
	key := string(scope) + ":" + scopeID
	previous := owner.values[key]
	merged, err := jsonpatch.MergeObject(previous, patch)
	if err != nil {
		owner.mu.Unlock()
		return dto.SettingsDelta{}, err
	}
	from := owner.version
	owner.values[key] = merged
	owner.version = from + 1
	if err := owner.persistLocked(); err != nil {
		owner.version = from
		if len(previous) == 0 {
			delete(owner.values, key)
		} else {
			owner.values[key] = previous
		}
		owner.mu.Unlock()
		return dto.SettingsDelta{}, err
	}
	to := owner.version
	owner.mu.Unlock()
	return dto.SettingsDelta{
		Scope: scope, ScopeID: scopeID, FromVersion: from, ToVersion: to,
		Patch: append(json.RawMessage(nil), patch...),
	}, nil
}

type persistedOwner struct {
	Version uint64                     `json:"version"`
	Values  map[string]json.RawMessage `json:"values"`
}

func (owner *Owner) persistLocked() error {
	if owner.path == "" {
		return nil
	}
	state := persistedOwner{Version: owner.version, Values: owner.values}
	data, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("settings: encode state: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(owner.path), 0o700); err != nil {
		return fmt.Errorf("settings: create state directory: %w", err)
	}
	tmp := owner.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("settings: write temporary state: %w", err)
	}
	if err := fsretry.Rename(tmp, owner.path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("settings: publish state: %w", err)
	}
	return nil
}

func validScope(scope dto.SettingsScope) bool {
	switch scope {
	case dto.SettingsGlobal, dto.SettingsProject, dto.SettingsSession, dto.SettingsRole:
		return true
	default:
		return false
	}
}
