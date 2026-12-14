package gui

import (
	"path/filepath"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestBridgeToolCapabilitiesOverlayFallback(t *testing.T) {
	dir := t.TempDir()
	b := &Bridge{
		appearancePath: filepath.Join(dir, "gui-appearance.json"),
	}

	snap, err := b.ToolCapabilities()
	if err != nil {
		t.Fatalf("ToolCapabilities: %v", err)
	}
	if len(snap.Capabilities) != 2 {
		t.Fatalf("expected 2 capabilities, got %d", len(snap.Capabilities))
	}

	updated, err := b.SetToolCapabilityEnabled(string(dto.ToolCapabilityComputerUse), false)
	if err != nil {
		t.Fatalf("SetToolCapabilityEnabled: %v", err)
	}
	if updated.Enabled || updated.Effective {
		t.Fatalf("expected computer_use disabled, got %+v", updated)
	}

	again, err := b.ToolCapabilities()
	if err != nil {
		t.Fatalf("ToolCapabilities after set: %v", err)
	}
	if again.Capabilities[0].Enabled {
		t.Fatalf("expected persisted computer_use=false, got %+v", again.Capabilities[0])
	}
}
