package workunit

import (
	"encoding/json"
	"testing"
)

func TestRecordWorktreeRoundTrip(t *testing.T) {
	want := Record{
		SchemaVersion: SchemaVersion,
		NodeID:        "node-1",
		Worktree: WorktreeRecord{
			Path:       "/tmp/wt/node-1",
			Branch:     "seelex/node-1",
			MainBranch: "main",
			BaseCommit: "abc123",
		},
	}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("marshal Record: %v", err)
	}
	var got Record
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal Record: %v", err)
	}
	if got != want {
		t.Fatalf("Record round-trip mismatch: got %+v, want %+v", got, want)
	}
}
