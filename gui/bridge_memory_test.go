package gui

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/limit/overlay"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/kernel/limit"
)

type testMemoryConsolidationPort struct{}

func (testMemoryConsolidationPort) MemoryConsolidationSettings(dataRoot string) (dto.MemoryConsolidationConfig, error) {
	cfg := limit.Get().MemoryConsolidation.ToDTO()
	if strings.TrimSpace(dataRoot) != "" {
		ov := overlay.Read(overlay.Path(dataRoot))
		if ov.MemoryConsolidationEnabled != nil {
			cfg.Enabled = *ov.MemoryConsolidationEnabled
			limit.SetMemoryConsolidationEnabled(cfg.Enabled)
		}
	}
	return cfg, nil
}

func (testMemoryConsolidationPort) SetMemoryConsolidationEnabled(dataRoot string, enabled bool) (dto.MemoryConsolidationConfig, error) {
	if strings.TrimSpace(dataRoot) != "" {
		if err := overlay.WriteMemoryConsolidationEnabled(overlay.Path(dataRoot), enabled); err != nil {
			return dto.MemoryConsolidationConfig{}, err
		}
	}
	limit.SetMemoryConsolidationEnabled(enabled)
	cfg := limit.Get().MemoryConsolidation.ToDTO()
	cfg.Enabled = enabled
	return cfg, nil
}

type fakeComposerActivityPort struct {
	calls []string
	err   error
}

func (f *fakeComposerActivityPort) NotifyComposerActivity(_ context.Context, sessionID string) error {
	f.calls = append(f.calls, sessionID)
	return f.err
}

func TestBridgeMemoryConsolidationTogglePersistsAndApplies(t *testing.T) {
	prev := limit.Get()
	t.Cleanup(func() { limit.Apply(prev) })

	dataRoot := t.TempDir()
	deps := newFakeApplication().deps()
	deps.MemoryConsolidation = testMemoryConsolidationPort{}
	bridge, err := NewBridge(deps, Options{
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

func TestBridgeMemoryConsolidationUnwiredReturnsError(t *testing.T) {
	bridge, err := NewBridge(newFakeApplication().deps(), Options{
		Title: "Seelex Memory Settings Unwired Test",
	})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	if _, err := bridge.MemoryConsolidationSettings(); err == nil {
		t.Fatal("expected error when MemoryConsolidation port is unwired")
	}
	if _, err := bridge.SetMemoryConsolidationEnabled(false); err == nil {
		t.Fatal("expected error when MemoryConsolidation port is unwired")
	}
}

func TestBridgeNotifyComposerActivity(t *testing.T) {
	// 1. Unwired port is a safe no-op.
	unwiredBridge, err := NewBridge(newFakeApplication().deps(), Options{
		Title: "Seelex Composer Activity Unwired Test",
	})
	if err != nil {
		t.Fatalf("NewBridge(unwired): %v", err)
	}
	if err := unwiredBridge.NotifyComposerActivity("s-1"); err != nil {
		t.Fatalf("expected safe no-op when unwired, got %v", err)
	}

	// 2. Wired port ignores blank sessionID and forwards trimmed sessionID.
	activity := &fakeComposerActivityPort{}
	deps := newFakeApplication().deps()
	deps.ComposerActivity = activity
	bridge, err := NewBridge(deps, Options{
		Title: "Seelex Composer Activity Wired Test",
	})
	if err != nil {
		t.Fatalf("NewBridge(wired): %v", err)
	}
	if err := bridge.NotifyComposerActivity("   "); err != nil {
		t.Fatalf("blank sessionID should be no-op, got %v", err)
	}
	if len(activity.calls) != 0 {
		t.Fatalf("blank sessionID must not invoke port, got %v", activity.calls)
	}
	if err := bridge.NotifyComposerActivity("  s-active-42  "); err != nil {
		t.Fatalf("NotifyComposerActivity: %v", err)
	}
	if len(activity.calls) != 1 || activity.calls[0] != "s-active-42" {
		t.Fatalf("unexpected activity calls: %v", activity.calls)
	}

	// 3. Port errors are propagated.
	wantErr := errors.New("hub unavailable")
	activity.err = wantErr
	if err := bridge.NotifyComposerActivity("s-active-42"); !errors.Is(err, wantErr) {
		t.Fatalf("expected error %v, got %v", wantErr, err)
	}
}
