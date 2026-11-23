package workunit

import "testing"

func TestSpawnRequestCarriesPersistence(t *testing.T) {
	req := SubsessionSpawnRequest{
		ParentSessionID: "main-1",
		SubSessionID:    "impl-wi-1",
		Kind:            KindSubagent,
		Persistence:     PersistenceBound,
		ProfileID:       "backend-coding",
		ProfileHash:     "sha256:abc",
		GoalID:          "goal-1",
		PlanID:          "plan-1",
		ItemID:          "wi-1",
		BatchID:         "batch-1",
	}
	if req.Persistence != PersistenceBound {
		t.Fatalf("got persistence %q, want %q", req.Persistence, PersistenceBound)
	}
	if req.ProfileID != "backend-coding" || req.ProfileHash != "sha256:abc" ||
		req.GoalID != "goal-1" || req.PlanID != "plan-1" || req.ItemID != "wi-1" || req.BatchID != "batch-1" {
		t.Fatalf("unexpected spawn request metadata: %+v", req)
	}

	kind, persistence, ok := NormalizeKind("teammate")
	if !ok || kind != KindSubagent || persistence != PersistenceBound {
		t.Fatalf("NormalizeKind(teammate) = (%q, %q, %v), want (subagent, bound, true)", kind, persistence, ok)
	}
	kind, persistence, ok = NormalizeKind("subagent")
	if !ok || kind != KindSubagent || persistence != PersistenceEphemeral {
		t.Fatalf("NormalizeKind(subagent) = (%q, %q, %v), want (subagent, ephemeral, true)", kind, persistence, ok)
	}
}
