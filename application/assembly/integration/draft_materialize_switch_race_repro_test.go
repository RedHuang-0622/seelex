package integration

import (
	"context"
	"sync"
	"testing"
	"time"
)

// blockingActivateMultiSessionEngine pauses the first draft materialization so
// the test can model a user switching back to the running session while the
// new session's engine is still loading.
type blockingActivateMultiSessionEngine struct {
	*multiSessionEngine
	mu              sync.Mutex
	blockID         string
	activateEntered chan string
	releaseActivate chan struct{}
	activateOnce    sync.Once
}

func (engine *blockingActivateMultiSessionEngine) blockOn(sessionID string) {
	engine.mu.Lock()
	engine.blockID = sessionID
	engine.mu.Unlock()
}

func (engine *blockingActivateMultiSessionEngine) ActivateSession(sessionID string) error {
	engine.mu.Lock()
	block := engine.blockID != "" && engine.blockID == sessionID
	engine.mu.Unlock()
	if block {
		engine.activateOnce.Do(func() {
			engine.activateEntered <- sessionID
			<-engine.releaseActivate
		})
	}
	return engine.multiSessionEngine.ActivateSession(sessionID)
}

// TestDraftMaterializationDoesNotStealLatestViewIntent pins the scenario:
// session A is running, the user enters a new draft, sends its first message
// (engine loading starts), then switches back to A before loading finishes.
// Materialization may finish in the background, but it must not override the
// user's later A selection.
func TestDraftMaterializationDoesNotStealLatestViewIntent(t *testing.T) {
	engine := &blockingActivateMultiSessionEngine{
		multiSessionEngine: newMultiSessionEngine(),
		activateEntered:    make(chan string, 1),
		releaseActivate:    make(chan struct{}),
	}
	service := newLegacyTestService(t, engine)
	if runtime, ok := service.Deps.Runtime.(*fakeRuntime); ok {
		// Mirror the production routed host: session switches use per-session
		// transition locks and can run while another draft is materializing.
		service.Deps.Runtime = &perSessionFakeRuntime{fakeRuntime: runtime}
	}
	ctx := context.Background()

	if err := service.components.submission.Submit(ctx, "task A"); err != nil {
		t.Fatal(err)
	}
	aID := engine.SessionID()
	select {
	case <-engine.started[aID]:
	case <-time.After(3 * time.Second):
		t.Fatalf("session A did not start:\n%s", dumpAllGoroutines())
	}

	if err := service.components.sessionDrafts.entry.Begin(); err != nil {
		t.Fatalf("BeginNewSession while A running: %v", err)
	}
	draftID := viewSnapshot(t, service.components.frontendSnapshot).Session.ID
	if draftID == "" {
		t.Fatal("draft session has no pre-assigned ID")
	}
	engine.blockOn(draftID)

	submitDone := make(chan error, 1)
	go func() {
		submitDone <- service.components.submitApplication.SubmitToSession(ctx, draftID, "new question")
	}()
	select {
	case activatedID := <-engine.activateEntered:
		if activatedID != draftID {
			t.Fatalf("engine activation ID = %q, want draft %q", activatedID, draftID)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("draft materialization did not reach engine activation:\n%s", dumpAllGoroutines())
	}

	if err := service.components.sessionResume.Resume(aID); err != nil {
		t.Fatalf("switch back to A while draft engine loads: %v", err)
	}
	if got := viewSnapshot(t, service.components.frontendSnapshot).Session.ID; got != aID {
		t.Fatalf("view after switching to A = %q, want %q", got, aID)
	}

	close(engine.releaseActivate)
	select {
	case err := <-submitDone:
		if err != nil {
			t.Fatalf("submit first draft question: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("draft submit did not finish:\n%s", dumpAllGoroutines())
	}

	if got := viewSnapshot(t, service.components.frontendSnapshot).Session.ID; got != aID {
		t.Fatalf("materialization stole view intent: active session = %q, want %q", got, aID)
	}
	materialized := false
	for _, row := range viewSnapshot(t, service.components.frontendSnapshot).Sessions {
		if row.ID != draftID {
			continue
		}
		materialized = true
		if row.Name != "new question" {
			t.Fatalf("materialized session title = %q, want %q", row.Name, "new question")
		}
	}
	if !materialized {
		t.Fatalf("materialized session %q missing from the directory while A remains visible", draftID)
	}

	if release := engine.release[draftID]; release != nil {
		close(release)
	}
	if release := engine.release[aID]; release != nil {
		close(release)
	}
	if err := service.components.lifecycleApplication.WaitForIdle(ctx); err != nil {
		t.Fatalf("WaitForIdle: %v", err)
	}

	if err := service.components.submitApplication.SubmitToSession(ctx, aID, "after race A"); err != nil {
		t.Fatalf("submit to old session after race: %v", err)
	}
	if err := service.components.lifecycleApplication.WaitForIdle(ctx); err != nil {
		t.Fatalf("WaitForIdle after old-session submit: %v", err)
	}
	if err := service.components.submitApplication.SubmitToSession(ctx, draftID, "after race new"); err != nil {
		t.Fatalf("submit to materialized session after race: %v", err)
	}
	if err := service.components.lifecycleApplication.WaitForIdle(ctx); err != nil {
		t.Fatalf("WaitForIdle after new-session submit: %v", err)
	}
}
