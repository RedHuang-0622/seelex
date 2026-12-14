package gui

import (
	"context"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

type stubToolCapabilityActions struct {
	snap    dto.ToolCapabilitiesSnapshot
	updated map[dto.ToolCapabilityID]bool
}

func (s *stubToolCapabilityActions) ToolCapabilities(_ context.Context) (dto.ToolCapabilitiesSnapshot, error) {
	out := dto.ToolCapabilitiesSnapshot{Capabilities: make([]dto.ToolCapabilityStatus, len(s.snap.Capabilities))}
	for i, cap := range s.snap.Capabilities {
		if enabled, ok := s.updated[cap.ID]; ok {
			cap.Enabled = enabled
			cap.Effective = enabled
		}
		out.Capabilities[i] = cap
	}
	return out, nil
}

func (s *stubToolCapabilityActions) SetToolCapabilityEnabled(_ context.Context, id dto.ToolCapabilityID, enabled bool) (dto.ToolCapabilityStatus, error) {
	if s.updated == nil {
		s.updated = map[dto.ToolCapabilityID]bool{}
	}
	s.updated[id] = enabled
	return dto.ToolCapabilityStatus{ID: id, Enabled: enabled, Effective: enabled}, nil
}

func (s *stubToolCapabilityActions) ResetBrowserProfile(_ context.Context) error { return nil }

func TestBridgeToolCapabilitiesDelegatesToPort(t *testing.T) {
	stub := &stubToolCapabilityActions{
		snap: dto.ToolCapabilitiesSnapshot{
			Capabilities: []dto.ToolCapabilityStatus{
				{ID: dto.ToolCapabilityComputerUse, Enabled: true, Effective: true},
				{ID: dto.ToolCapabilityBrowserUse, Enabled: true, Effective: true},
			},
		},
	}
	b := &Bridge{
		ctx:  context.Background(),
		deps: Dependencies{ToolCapabilities: stub},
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
