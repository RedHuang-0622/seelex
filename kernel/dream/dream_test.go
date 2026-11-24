package dream

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store/memory"
)

func TestDreamIdempotentSameWindow(t *testing.T) {
	ctx := context.Background()
	target := Target{BaseDir: t.TempDir(), Scope: memory.ScopeProject, WorkDir: t.TempDir()}
	cfg := dto.DefaultDreamConfig()
	cfg.Enabled = true

	sessions := makeTestSessions(5)
	src := &fakeSessionSource{sessions: sessions}
	ledger := newFakeMemoryLedger()
	store := newFakeDreamStore()
	completer := &fakeCompleter{
		reply: `[{"id":"build-tags","kind":"fact","confidence":"observed","salience":0.9,"title":"Use gui build tag","body":"Use -tags gui,desktop,production for GUI builds.","tags":["build"],"evidence":[{"session_id":"s1","from_turn":1,"to_turn":2,"quote":"always pass -tags gui"}]}]`,
	}

	coord := NewCoordinator(src, ledger, store, completer, nil)

	report1, dec1, err := coord.RunCycle(ctx, target, dto.DreamTriggerManual, cfg)
	if err != nil {
		t.Fatalf("first RunCycle failed: %v", err)
	}
	if !dec1.Allow {
		t.Fatalf("expected first run allowed, got reason=%q", dec1.Reason)
	}
	if len(report1.Added) == 0 {
		t.Fatalf("expected first run len(Added) > 0, got 0")
	}

	report2, dec2, err := coord.RunCycle(ctx, target, dto.DreamTriggerManual, cfg)
	if err != nil {
		t.Fatalf("second RunCycle failed: %v", err)
	}
	if dec2.Allow || dec2.Reason != dto.DreamGateWindowAlreadyProcessed {
		t.Fatalf("expected second run blocked by %q, got allow=%v reason=%q",
			dto.DreamGateWindowAlreadyProcessed, dec2.Allow, dec2.Reason)
	}
	if len(report2.Added) != 0 {
		t.Fatalf("expected second run len(Added) == 0, got %v", report2.Added)
	}
}

func TestDreamObservedNeverOverriddenByInferred(t *testing.T) {
	existing := []memory.Entry{
		{
			ID:         "build-tags",
			Title:      "Observed build tags",
			Body:       "Verified build command.",
			Confidence: memory.ConfidenceObserved,
			Origin:     memory.OriginSession,
		},
	}
	candidates := []Candidate{
		{
			ID:         "build-tags",
			Kind:       memory.KindFact,
			Confidence: memory.ConfidenceInferred,
			Salience:   0.95,
			Title:      "Guessed build tags",
			Body:       "Maybe another tag is needed.",
			Evidence: []memory.Evidence{
				{SessionID: "s1", FromTurn: 1, ToTurn: 1, Quote: "maybe tag"},
			},
		},
	}

	plan := MergeCandidates(candidates, existing, Target{Scope: memory.ScopeProject}, "dream-1", nil)
	if len(plan.Changes) != 0 {
		t.Fatalf("expected 0 changes when inferred tries to override observed, got %d", len(plan.Changes))
	}
	if len(plan.Skipped) != 1 || plan.Skipped[0].Reason != "inferred_cannot_override_observed" {
		t.Fatalf("expected skip reason inferred_cannot_override_observed, got %+v", plan.Skipped)
	}
}

func TestDreamSecretGuardBlocksCredentials(t *testing.T) {
	candidates := []Candidate{
		{
			ID:         "openai-key",
			Kind:       memory.KindFact,
			Confidence: memory.ConfidenceObserved,
			Salience:   0.9,
			Title:      "API key",
			Body:       "Use sk-proj-abcdefghijklmnopqrstuvwxyz123456 for tests.",
			Evidence:   []memory.Evidence{{SessionID: "s1", FromTurn: 1, ToTurn: 1, Quote: "use key"}},
		},
		{
			ID:         "gh-token",
			Kind:       memory.KindFact,
			Confidence: memory.ConfidenceObserved,
			Salience:   0.9,
			Title:      "GitHub token",
			Body:       "Token is ghp_1234567890abcdefghij1234567890.",
			Evidence:   []memory.Evidence{{SessionID: "s1", FromTurn: 2, ToTurn: 2, Quote: "ghp token"}},
		},
		{
			ID:         "priv-key",
			Kind:       memory.KindFact,
			Confidence: memory.ConfidenceObserved,
			Salience:   0.9,
			Title:      "SSH key",
			Body:       "-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcw\n-----END PRIVATE KEY-----",
			Evidence:   []memory.Evidence{{SessionID: "s1", FromTurn: 3, ToTurn: 3, Quote: "private key"}},
		},
	}

	plan := MergeCandidates(candidates, nil, Target{Scope: memory.ScopeProject}, "dream-sec", nil)
	if len(plan.Changes) != 0 {
		t.Fatalf("expected 0 changes for secret candidates, got %d", len(plan.Changes))
	}
	if len(plan.Skipped) != 3 {
		t.Fatalf("expected 3 skipped items, got %d", len(plan.Skipped))
	}
	for i, item := range plan.Skipped {
		if item.Reason != "secret_detected" {
			t.Fatalf("item %d expected secret_detected, got %q", i, item.Reason)
		}
	}
}

func TestDreamGateShortCircuitMatrix(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	target := Target{BaseDir: t.TempDir(), Scope: memory.ScopeProject}

	t.Run("G1_disabled_blocks_scheduled_but_manual_skips", func(t *testing.T) {
		cfg := dto.DefaultDreamConfig()
		cfg.Enabled = false
		src := &fakeSessionSource{sessions: makeTestSessions(5)}
		store := newFakeDreamStore()
		gate := NewGate(src, store, func() time.Time { return now })

		res, err := gate.Evaluate(ctx, target, dto.DreamTriggerScheduled, cfg, "r1", false)
		if err != nil {
			t.Fatal(err)
		}
		if res.Decision.Allow || res.Decision.Reason != dto.DreamGateDisabled {
			t.Fatalf("expected disabled, got %+v", res.Decision)
		}

		resManual, err := gate.Evaluate(ctx, target, dto.DreamTriggerManual, cfg, "r2", false)
		if err != nil {
			t.Fatal(err)
		}
		if !resManual.Decision.Allow {
			t.Fatalf("expected manual to bypass G1/G2, got %+v", resManual.Decision)
		}
	})

	t.Run("G1_waiting_cooldown", func(t *testing.T) {
		cfg := dto.DefaultDreamConfig()
		cfg.Enabled = true
		cfg.Cooldown = 24 * time.Hour
		src := &fakeSessionSource{sessions: makeTestSessions(5)}
		store := newFakeDreamStore()
		store.state.LastSuccessAt = now.Add(-2 * time.Hour)
		gate := NewGate(src, store, func() time.Time { return now })

		res, err := gate.Evaluate(ctx, target, dto.DreamTriggerScheduled, cfg, "r1", false)
		if err != nil {
			t.Fatal(err)
		}
		if res.Decision.Allow || res.Decision.Reason != dto.DreamGateWaitingCooldown {
			t.Fatalf("expected waiting_cooldown, got %+v", res.Decision)
		}
	})

	t.Run("G2_scope_busy_and_waiting_idle", func(t *testing.T) {
		cfg := dto.DefaultDreamConfig()
		cfg.Enabled = true
		src := &fakeSessionSource{sessions: makeTestSessions(5), activeCount: 1}
		store := newFakeDreamStore()
		gate := NewGate(src, store, func() time.Time { return now })

		resBusy, err := gate.Evaluate(ctx, target, dto.DreamTriggerIdleAuto, cfg, "r1", false)
		if err != nil {
			t.Fatal(err)
		}
		if resBusy.Decision.Allow || resBusy.Decision.Reason != dto.DreamGateScopeBusy {
			t.Fatalf("expected scope_busy, got %+v", resBusy.Decision)
		}

		src.activeCount = 0
		src.lastActivity = now.Add(-5 * time.Minute)
		resIdle, err := gate.Evaluate(ctx, target, dto.DreamTriggerIdleAuto, cfg, "r2", false)
		if err != nil {
			t.Fatal(err)
		}
		if resIdle.Decision.Allow || resIdle.Decision.Reason != dto.DreamGateWaitingIdle {
			t.Fatalf("expected waiting_idle, got %+v", resIdle.Decision)
		}
	})

	t.Run("G3_excludes_dream_sessions_and_checks_insufficient_signal", func(t *testing.T) {
		cfg := dto.DefaultDreamConfig()
		cfg.Enabled = true
		cfg.MinSessions = 2
		cfg.MinUserTurns = 4
		dreamOnly := makeTestSessions(3)
		for i := range dreamOnly {
			dreamOnly[i].Meta.SessionKind = "dream"
		}
		src := &fakeSessionSource{sessions: dreamOnly, lastActivity: now.Add(-1 * time.Hour)}
		store := newFakeDreamStore()
		gate := NewGate(src, store, func() time.Time { return now })

		res, err := gate.Evaluate(ctx, target, dto.DreamTriggerScheduled, cfg, "r1", false)
		if err != nil {
			t.Fatal(err)
		}
		if res.Decision.Allow || res.Decision.Reason != dto.DreamGateInsufficientSignal {
			t.Fatalf("expected insufficient_signal when only dream sessions exist, got %+v", res.Decision)
		}
	})

	t.Run("G4_lease_held_blocks_even_manual", func(t *testing.T) {
		cfg := dto.DefaultDreamConfig()
		src := &fakeSessionSource{sessions: makeTestSessions(5)}
		store := newFakeDreamStore()
		store.leaseHeld = true
		gate := NewGate(src, store, func() time.Time { return now })

		res, err := gate.Evaluate(ctx, target, dto.DreamTriggerManual, cfg, "r1", true)
		if err != nil {
			t.Fatal(err)
		}
		if res.Decision.Allow || res.Decision.Reason != dto.DreamGateLeaseHeld {
			t.Fatalf("expected lease_held, got %+v", res.Decision)
		}
	})
}

func TestDreamBudgetPartialStop(t *testing.T) {
	ctx := context.Background()
	target := Target{BaseDir: t.TempDir(), Scope: memory.ScopeProject}
	cfg := dto.DefaultDreamConfig()
	cfg.Enabled = true
	cfg.MaxSessionsPerRun = 5
	cfg.MaxCalls = 2
	cfg.MaxInputTokens = 120_000

	src := &fakeSessionSource{sessions: makeTestSessions(5)}
	ledger := newFakeMemoryLedger()
	store := newFakeDreamStore()
	completer := &fakeCompleter{
		reply: `[{"id":"fact-1","kind":"fact","confidence":"observed","salience":0.8,"title":"Fact","body":"Confirmed fact.","tags":["t"],"evidence":[{"session_id":"s1","from_turn":1,"to_turn":1,"quote":"q"}]}]`,
	}

	coord := NewCoordinator(src, ledger, store, completer, nil)
	report, dec, err := coord.RunCycle(ctx, target, dto.DreamTriggerManual, cfg)
	if err != nil {
		t.Fatalf("RunCycle failed: %v", err)
	}
	if !dec.Allow {
		t.Fatalf("expected allowed, got %+v", dec)
	}
	if !report.Partial {
		t.Fatalf("expected Partial=true when MaxCalls=2 < 5 sessions")
	}
	if report.UsedCalls != 2 {
		t.Fatalf("expected UsedCalls=2, got %d", report.UsedCalls)
	}
	if len(store.state.ProcessedSessions) != 2 {
		t.Fatalf("expected only 2 processed sessions watermarked, got %d", len(store.state.ProcessedSessions))
	}
	if store.state.LastWindowHash != "" {
		t.Fatalf("expected LastWindowHash empty on partial run, got %q", store.state.LastWindowHash)
	}
}

func makeTestSessions(n int) []SessionTranscript {
	out := make([]SessionTranscript, 0, n)
	for i := 1; i <= n; i++ {
		sid := fmt.Sprintf("s%d", i)
		events := make([]SessionEvent, 0, 8)
		for turn := 1; turn <= 4; turn++ {
			events = append(events,
				SessionEvent{Seq: uint64(turn*2 - 1), Role: "user", Text: fmt.Sprintf("session %s user turn %d", sid, turn)},
				SessionEvent{Seq: uint64(turn * 2), Role: "assistant", Text: fmt.Sprintf("session %s assistant conclusion %d", sid, turn)},
			)
		}
		out = append(out, SessionTranscript{
			Meta: SessionMeta{
				SessionID:   sid,
				SessionKind: "chat",
				HeadSeq:     uint64(len(events)),
				UpdatedAt:   time.Date(2026, 11, 24, 10, i, 0, 0, time.UTC),
			},
			Events: events,
		})
	}
	return out
}

type fakeSessionSource struct {
	sessions     []SessionTranscript
	activeCount  int
	lastActivity time.Time
}

func (f *fakeSessionSource) ListCandidates(_ context.Context, _ Target) ([]SessionMeta, error) {
	metas := make([]SessionMeta, 0, len(f.sessions))
	for _, s := range f.sessions {
		metas = append(metas, s.Meta)
	}
	return metas, nil
}

func (f *fakeSessionSource) ReadTranscript(_ context.Context, _ Target, sessionID string) (SessionTranscript, error) {
	for _, s := range f.sessions {
		if s.Meta.SessionID == sessionID {
			return s, nil
		}
	}
	return SessionTranscript{}, fmt.Errorf("session %s not found", sessionID)
}

func (f *fakeSessionSource) HasActiveOrPending(_ context.Context, _ Target) (int, time.Time, error) {
	return f.activeCount, f.lastActivity, nil
}

type fakeMemoryLedger struct {
	entries map[string]memory.Entry
	seq     uint64
}

func newFakeMemoryLedger() *fakeMemoryLedger {
	return &fakeMemoryLedger{entries: make(map[string]memory.Entry)}
}

func (f *fakeMemoryLedger) Load(_, scope string) (memory.State, error) {
	entries := make([]memory.Entry, 0, len(f.entries))
	for _, e := range f.entries {
		entries = append(entries, e)
	}
	return memory.State{Scope: scope, Entries: entries, Rows: int(f.seq)}, nil
}

func (f *fakeMemoryLedger) Apply(_ string, change memory.Change) (memory.Receipt, error) {
	f.seq++
	if change.Action == memory.ActionRemove {
		delete(f.entries, change.ID)
	} else {
		f.entries[change.ID] = memory.Entry{
			ID:         change.ID,
			Title:      change.Title,
			Body:       change.Body,
			Tags:       change.Tags,
			Origin:     change.Origin,
			DreamID:    change.DreamID,
			Kind:       change.Kind,
			Confidence: change.Confidence,
			Evidence:   change.Evidence,
			Seq:        f.seq,
		}
	}
	return memory.Receipt{Scope: change.Scope, ID: change.ID, Action: change.Action, Seq: f.seq, Entries: len(f.entries)}, nil
}

func (f *fakeMemoryLedger) CompactIfNeeded(_, _ string, _ int) error {
	return nil
}

type fakeDreamStore struct {
	state     DreamState
	leaseHeld bool
	reports   []dto.DreamRunReport
}

func newFakeDreamStore() *fakeDreamStore {
	return &fakeDreamStore{}
}

func (f *fakeDreamStore) LoadState(_, _ string) (DreamState, error) {
	return f.state, nil
}

func (f *fakeDreamStore) SaveStateAtomic(_, _ string, state DreamState) error {
	f.state = state
	return nil
}

func (f *fakeDreamStore) TryAcquireLease(_, scope, runID string, ttl time.Duration) (Lease, bool, error) {
	if f.leaseHeld {
		return Lease{}, false, nil
	}
	f.leaseHeld = true
	now := time.Now().UTC()
	return Lease{RunID: runID, Scope: scope, AcquiredAt: now, ExpiresAt: now.Add(ttl), Path: "fake.lock"}, true, nil
}

func (f *fakeDreamStore) ReleaseLease(_ Lease) error {
	f.leaseHeld = false
	return nil
}

func (f *fakeDreamStore) SaveRunReportAtomic(_, _ string, report dto.DreamRunReport) (string, string, error) {
	f.reports = append(f.reports, report)
	return "run.json", "report.md", nil
}

type fakeCompleter struct {
	reply string
	err   error
	calls int
}

func (f *fakeCompleter) Complete(_ context.Context, req CompletionRequest) (CompletionResponse, error) {
	f.calls++
	if f.err != nil {
		return CompletionResponse{}, f.err
	}
	tokens := len(strings.Fields(req.UserPrompt)) + 10
	return CompletionResponse{Text: f.reply, InputTokens: tokens, OutputTokens: 50}, nil
}
