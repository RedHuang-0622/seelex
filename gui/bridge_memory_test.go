package gui

import (
	"path/filepath"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/limit/overlay"
	"github.com/RedHuang-0622/seelex/kernel/limit"
)

func TestBridgeMemoryConsolidationTogglePersistsAndApplies(t *testing.T) {
	prev := limit.Get()
	t.Cleanup(func() { limit.Apply(prev) })

	dataRoot := t.TempDir()
	bridge, err := NewBridge(newFakeApplication().deps(), Options{
		Title:          "Seelex Memory Settings Test",
		AppearancePath: filepath.Join(dataRoot, "gui-appearance.json"),
	})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}

	initial, err := bridge.MemoryConsolidationSettings()
	if err != nil {
		t.Fatalf("MemoryConsolidationSettings: %v", err)
	}
	if !initial.Enabled {
		t.Fatalf("expected default enabled=true, got %+v", initial)
	}

	disabled, err := bridge.SetMemoryConsolidationEnabled(false)
	if err != nil {
		t.Fatalf("SetMemoryConsolidationEnabled(false): %v", err)
	}
	if disabled.Enabled {
		t.Fatalf("expected disabled.Enabled=false, got %+v", disabled)
	}
	if limit.MemoryConsolidationEnabled() {
		t.Fatalf("expected active limit to reflect disabled=false")
	}
	ov := overlay.Read(overlay.Path(dataRoot))
	if ov.MemoryConsolidationEnabled == nil || *ov.MemoryConsolidationEnabled {
		t.Fatalf("expected persisted overlay false, got %+v", ov.MemoryConsolidationEnabled)
	}

	// 重新读取与开启
	reEnabled, err := bridge.SetMemoryConsolidationEnabled(true)
	if err != nil {
		t.Fatalf("SetMemoryConsolidationEnabled(true): %v", err)
	}
	if !reEnabled.Enabled || !limit.MemoryConsolidationEnabled() {
		t.Fatalf("expected re-enabled=true, got %+v", reEnabled)
	}
}
