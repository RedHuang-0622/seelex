//go:build !tui && !im

package entry

import (
	"path/filepath"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/limit/overlay"
	"github.com/RedHuang-0622/seelex/gui"
	"github.com/RedHuang-0622/seelex/kernel/limit"
)

func TestAttachSplitGUILocalPortsWiresMemoryAndAgentProfiles(t *testing.T) {
	prev := limit.Get()
	t.Cleanup(func() { limit.Apply(prev) })

	dataRoot := t.TempDir()
	var deps gui.Dependencies
	attachSplitGUILocalPorts(&deps, filepath.Join(dataRoot, "sessions.json"))

	if deps.AgentProfiles == nil {
		t.Fatal("expected AgentProfiles to be wired")
	}
	if deps.MemoryConsolidation == nil {
		t.Fatal("expected MemoryConsolidation to be wired")
	}

	disabled, err := deps.MemoryConsolidation.SetMemoryConsolidationEnabled(dataRoot, false)
	if err != nil {
		t.Fatalf("SetMemoryConsolidationEnabled(false): %v", err)
	}
	if disabled.Enabled || limit.MemoryConsolidationEnabled() {
		t.Fatalf("expected disabled=false, got cfg=%+v active=%v", disabled, limit.MemoryConsolidationEnabled())
	}
	ov := overlay.Read(overlay.Path(dataRoot))
	if ov.MemoryConsolidationEnabled == nil || *ov.MemoryConsolidationEnabled {
		t.Fatalf("expected persisted overlay=false, got %+v", ov.MemoryConsolidationEnabled)
	}

	readBack, err := deps.MemoryConsolidation.MemoryConsolidationSettings(dataRoot)
	if err != nil {
		t.Fatalf("MemoryConsolidationSettings: %v", err)
	}
	if readBack.Enabled {
		t.Fatalf("expected readBack.Enabled=false, got %+v", readBack)
	}
}
