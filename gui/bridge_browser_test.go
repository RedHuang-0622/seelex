package gui

import (
	"context"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/driver/port"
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

type stubBrowserProjectionActions struct {
	handoffCalls []struct {
		sessionID string
		requestID string
		action    string
	}
	projectionSessionID string
}

func (s *stubBrowserProjectionActions) BrowserProjection(_ context.Context, sessionID string) (dto.BrowserProjectionFrame, error) {
	s.projectionSessionID = sessionID
	return dto.BrowserProjectionFrame{SessionID: sessionID, State: dto.BrowserIdle}, nil
}

func (s *stubBrowserProjectionActions) BrowserTabs(_ context.Context, _ string) ([]dto.BrowserTabSummary, error) {
	return nil, nil
}

func (s *stubBrowserProjectionActions) BrowserFocusExternalWindow(_ context.Context, _ string) error {
	return nil
}

func (s *stubBrowserProjectionActions) BrowserResolveHandoff(_ context.Context, sessionID, requestID, action string) error {
	s.handoffCalls = append(s.handoffCalls, struct {
		sessionID string
		requestID string
		action    string
	}{sessionID, requestID, action})
	return nil
}

func (s *stubBrowserProjectionActions) BrowserUserInput(_ context.Context, input dto.BrowserUserInput) (dto.BrowserProjectionFrame, error) {
	return dto.BrowserProjectionFrame{SessionID: input.SessionID}, nil
}

var _ port.BrowserProjectionActions = (*stubBrowserProjectionActions)(nil)

func TestBridgeBrowserResolveHandoffPassesSessionID(t *testing.T) {
	stub := &stubBrowserProjectionActions{}
	b := &Bridge{ctx: context.Background(), deps: Dependencies{BrowserProjection: stub}}
	for _, action := range []string{"resume", "abort"} {
		if err := b.BrowserResolveHandoff(" sess-1 ", " req-1 ", action); err != nil {
			t.Fatalf("BrowserResolveHandoff(%s): %v", action, err)
		}
	}
	if len(stub.handoffCalls) != 2 {
		t.Fatalf("handoff calls = %d, want 2", len(stub.handoffCalls))
	}
	for i, want := range []string{"resume", "abort"} {
		got := stub.handoffCalls[i]
		if got.sessionID != "sess-1" || got.requestID != "req-1" || got.action != want {
			t.Fatalf("call[%d] = %+v, want session sess-1 req-1 action %s", i, got, want)
		}
	}
}
