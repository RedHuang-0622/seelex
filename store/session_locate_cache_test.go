package store

import (
	"testing"

	storelayout "github.com/RedHuang-0622/seelex/store/internal/layout"
)

func TestSessionGranularLocateCacheHitAndInvalidation(t *testing.T) {
	router := newSessionGranularRouter(t)
	granular := NewSessionGranularStore(router)
	granular.SetProjectSource(func() []string {
		return []string{"proj-a", "proj-b", "proj-c"}
	})

	if err := granular.SaveCommit("proj-b", "sess-1", Commit{}); err != nil {
		t.Fatalf("SaveCommit proj-b/sess-1: %v", err)
	}
	if err := granular.SaveSessionTitle("proj-b", "sess-1", "Hello Title"); err != nil {
		t.Fatalf("SaveSessionTitle: %v", err)
	}

	// SessionsOf on v8 layout must preserve Title/Status without double meta reads.
	infos, err := granular.SessionsOf("proj-b")
	if err != nil {
		t.Fatalf("SessionsOf: %v", err)
	}
	if len(infos) != 1 || infos[0].ID != "sess-1" || infos[0].Title != "Hello Title" || infos[0].Status != StatusActive {
		t.Fatalf("SessionsOf(proj-b) = %+v", infos)
	}

	// ResolveProjectForSession populates and hits locateCache.
	if got := granular.ResolveProjectForSession("sess-1"); got != "proj-b" {
		t.Fatalf("ResolveProjectForSession(sess-1) = %q, want proj-b", got)
	}
	if cached, ok := granular.locateCache.get("sess-1"); !ok || cached != "proj-b" {
		t.Fatalf("locateCache.get(sess-1) = (%q, %v), want (proj-b, true)", cached, ok)
	}

	// Verify sessionDir is positively cached in layout.IsSessionDir before delete.
	jsonRepo, ok := router.jsonRepository()
	if !ok {
		t.Fatal("expected jsonRepository")
	}
	sessionDir := jsonRepo.sessionDir(Key{ProjectID: "proj-b", SessionID: "sess-1"})
	if !storelayout.IsSessionDir(sessionDir) {
		t.Fatalf("expected IsSessionDir(%q) = true before delete", sessionDir)
	}

	// Delete must invalidate both locateCache and layout.IsSessionDir positive cache.
	if err := granular.Delete("proj-b", "sess-1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, ok := granular.locateCache.get("sess-1"); ok {
		t.Fatal("expected locateCache entry to be evicted after Delete")
	}
	if storelayout.IsSessionDir(sessionDir) {
		t.Fatalf("expected IsSessionDir(%q) = false after Delete", sessionDir)
	}
	if got := granular.ResolveProjectForSession("sess-1"); got != "" {
		t.Fatalf("ResolveProjectForSession after Delete = %q, want empty", got)
	}

	// Re-creating the session in another project must be observed immediately.
	if err := granular.SaveCommit("proj-c", "sess-1", Commit{}); err != nil {
		t.Fatalf("SaveCommit proj-c/sess-1: %v", err)
	}
	if got := granular.ResolveProjectForSession("sess-1"); got != "proj-c" {
		t.Fatalf("ResolveProjectForSession after move = %q, want proj-c", got)
	}
}
