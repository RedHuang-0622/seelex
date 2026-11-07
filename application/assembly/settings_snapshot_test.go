package assembly

import (
	"encoding/json"
	"testing"
)

func TestApplySettingsSnapshotRejectsOlderVersion(t *testing.T) {
	service := &Service{serviceState: &serviceState{}}
	if !service.ApplySettingsSnapshot(2, json.RawMessage(`{"mode":"new"}`)) {
		t.Fatal("initial snapshot rejected")
	}
	if service.ApplySettingsSnapshot(1, json.RawMessage(`{"mode":"old"}`)) {
		t.Fatal("older snapshot accepted")
	}
	version, values := service.SettingsSnapshot()
	if version != 2 || string(values) != `{"mode":"new"}` {
		t.Fatalf("snapshot = %d %s", version, values)
	}
}
