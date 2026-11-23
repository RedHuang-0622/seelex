package sessiondapp

import (
	"bytes"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/workunit"
)

func TestSessiondNormalizesLegacyTeammateKind(t *testing.T) {
	var errOut bytes.Buffer
	opts, err := normalizeSessiond(SessiondOptions{
		Version:    "test",
		Role:       SessiondRoleSubsession,
		Kind:       SessiondKindTeammate,
		ParentUPID: "upid-parent-1",
		ErrOut:     &errOut,
	})
	if err != nil {
		t.Fatalf("normalizeSessiond legacy teammate failed: %v", err)
	}
	if opts.Kind != SessiondKindSubagent {
		t.Fatalf("got kind %q, want %q", opts.Kind, SessiondKindSubagent)
	}
	if opts.Persistence != string(workunit.PersistenceBound) {
		t.Fatalf("got persistence %q, want %q", opts.Persistence, workunit.PersistenceBound)
	}
	if !strings.Contains(errOut.String(), "teammate") {
		t.Fatalf("expected deprecation warning on ErrOut, got %q", errOut.String())
	}

	// Explicit ephemeral persistence on subagent must be accepted.
	opts2, err := normalizeSessiond(SessiondOptions{
		Version:     "test",
		Role:        SessiondRoleSubsession,
		Kind:        SessiondKindSubagent,
		Persistence: string(workunit.PersistenceEphemeral),
		ParentUPID:  "upid-parent-1",
	})
	if err != nil {
		t.Fatalf("normalizeSessiond subagent ephemeral failed: %v", err)
	}
	if opts2.Persistence != string(workunit.PersistenceEphemeral) {
		t.Fatalf("got persistence %q, want %q", opts2.Persistence, workunit.PersistenceEphemeral)
	}

	// Invalid persistence must be rejected.
	if _, err := normalizeSessiond(SessiondOptions{
		Version:     "test",
		Role:        SessiondRoleSubsession,
		Kind:        SessiondKindSubagent,
		Persistence: "bogus",
		ParentUPID:  "upid-parent-1",
	}); err == nil {
		t.Fatalf("expected invalid --persistence to fail")
	}
}
