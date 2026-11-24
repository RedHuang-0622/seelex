package dream

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store/memory"
)

func TestMergeCandidatesRejectsMissingEvidenceAndRoutesInferredToInbox(t *testing.T) {
	candidates := []Candidate{
		{
			ID:         "no-ev",
			Kind:       memory.KindFact,
			Confidence: memory.ConfidenceObserved,
			Salience:   0.9,
			Title:      "No evidence",
			Body:       "Should be rejected.",
		},
		{
			ID:         "soft-pref",
			Kind:       memory.KindPreference,
			Confidence: memory.ConfidenceInferred,
			Salience:   0.4,
			Title:      "Prefer concise logs",
			Body:       "User seems to prefer concise output.",
			Evidence:   []memory.Evidence{{SessionID: "s1", FromTurn: 1, ToTurn: 1, Quote: "keep it short"}},
		},
	}

	plan := MergeCandidates(candidates, nil, Target{Scope: memory.ScopeProject}, "dream-1", nil)
	if len(plan.Skipped) != 1 || plan.Skipped[0].Reason != "missing_evidence" {
		t.Fatalf("expected missing_evidence skip, got %+v", plan.Skipped)
	}
	if len(plan.InboxIDs) != 1 || plan.InboxIDs[0] != "soft-pref" {
		t.Fatalf("expected soft-pref routed to Inbox, got %+v", plan.InboxIDs)
	}
	if len(plan.Changes) != 1 || plan.Changes[0].Confidence != memory.ConfidenceInferred {
		t.Fatalf("expected inferred change, got %+v", plan.Changes)
	}
}

func TestMergeCandidatesPointerPathVerification(t *testing.T) {
	workDir := t.TempDir()
	existingRel := "docs/guide.md"
	fullPath := filepath.Join(workDir, filepath.FromSlash(existingRel))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullPath, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}

	checker := OSPathChecker{}
	if checker.Exists(workDir, "../outside.txt") {
		t.Fatalf("OSPathChecker must reject parent traversal")
	}

	candidates := []Candidate{
		{
			ID:         "ptr-ok",
			Kind:       memory.KindPointer,
			Confidence: memory.ConfidenceObserved,
			Salience:   0.9,
			Title:      "Guide doc",
			Body:       "See docs/guide.md for details.",
			Evidence:   []memory.Evidence{{SessionID: "s1", FromTurn: 1, ToTurn: 1, Quote: "docs/guide.md"}},
		},
		{
			ID:         "ptr-missing",
			Kind:       memory.KindPointer,
			Confidence: memory.ConfidenceObserved,
			Salience:   0.9,
			Title:      "Missing doc",
			Body:       "See docs/missing.md for details.",
			Evidence:   []memory.Evidence{{SessionID: "s1", FromTurn: 2, ToTurn: 2, Quote: "docs/missing.md"}},
		},
	}

	plan := MergeCandidates(candidates, nil, Target{Scope: memory.ScopeProject, WorkDir: workDir}, "dream-ptr", checker)
	if len(plan.AddedIDs) != 1 || plan.AddedIDs[0] != "ptr-ok" {
		t.Fatalf("expected ptr-ok added, got %+v", plan.AddedIDs)
	}
	if len(plan.Skipped) != 1 || plan.Skipped[0].Reason != "path_not_found" {
		t.Fatalf("expected ptr-missing skipped with path_not_found, got %+v", plan.Skipped)
	}
}

func TestRunCycleFailureDoesNotAdvanceWatermark(t *testing.T) {
	ctx := context.Background()
	target := Target{BaseDir: t.TempDir(), Scope: memory.ScopeProject}
	cfg := dto.DefaultDreamConfig()
	cfg.Enabled = true

	src := &fakeSessionSource{sessions: makeTestSessions(2)}
	ledger := newFakeMemoryLedger()
	store := newFakeDreamStore()
	completer := &fakeCompleter{err: errors.New("upstream 503")}

	coord := NewCoordinator(src, ledger, store, completer, nil)
	_, _, err := coord.RunCycle(ctx, target, dto.DreamTriggerManual, cfg)
	if err == nil {
		t.Fatalf("expected RunCycle error on completer failure")
	}
	if len(store.state.ProcessedSessions) != 0 || store.state.LastWindowHash != "" {
		t.Fatalf("expected no watermark advance on failure, got %+v", store.state)
	}
	if store.leaseHeld {
		t.Fatalf("expected lease released on failure")
	}
}
