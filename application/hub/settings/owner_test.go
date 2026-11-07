package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestOwnerCommitsMonotonicScopedDeltas(t *testing.T) {
	owner := New()
	first, err := owner.Commit(dto.SettingsSession, "s-1", json.RawMessage(`{"effort":"high"}`))
	if err != nil || first.FromVersion != 0 || first.ToVersion != 1 {
		t.Fatalf("first delta = %+v/%v", first, err)
	}
	second, err := owner.Commit(dto.SettingsRole, "reviewer", json.RawMessage(`{"account":"a1"}`))
	if err != nil || second.FromVersion != 1 || second.ToVersion != 2 {
		t.Fatalf("second delta = %+v/%v", second, err)
	}
	snapshot, err := owner.Snapshot()
	if err != nil || snapshot.Version != 2 || !json.Valid(snapshot.Values) {
		t.Fatalf("snapshot = %+v/%v", snapshot, err)
	}
	if _, err := owner.Commit(dto.SettingsSession, "", json.RawMessage(`{}`)); err == nil {
		t.Fatal("scoped patch without id was accepted")
	}
}

func TestPersistentOwnerMergesAndReloadsScopedState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	owner, err := NewPersistent(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Commit(dto.SettingsGlobal, "", json.RawMessage(
		`{"provider":"openai","api_key_set":true}`,
	)); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Commit(dto.SettingsGlobal, "", json.RawMessage(
		`{"window":5,"api_key_set":false}`,
	)); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewPersistent(path)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := reloaded.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Version != 2 {
		t.Fatalf("reloaded version = %d, want 2", snapshot.Version)
	}
	var values map[string]map[string]any
	if err := json.Unmarshal(snapshot.Values, &values); err != nil {
		t.Fatal(err)
	}
	global := values["global:"]
	if global["provider"] != "openai" || global["api_key_set"] != false || global["window"] != float64(5) {
		t.Fatalf("global settings = %+v", global)
	}
}

func TestPersistentOwnerRejectsCorruptState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{not-json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewPersistent(path); err == nil {
		t.Fatal("corrupt persisted settings must fail explicitly")
	}
}
