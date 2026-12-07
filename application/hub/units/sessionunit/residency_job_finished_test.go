package sessionunit

import (
	"encoding/json"
	"testing"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestResidencyRecordsFinishedJobTerminalPayload(t *testing.T) {
	r := New(Options{})
	sessionID := "sess-job-backfill"
	r.NoteJobEvent(sessionID, contracthub.HostEventJobStarted, json.RawMessage(`{"handle":"bt-7","kind":"process","title":"go test ./pkg/foo"}`))

	finishedPayload, err := json.Marshal(contracthub.JobEventPayload{
		Handle:      "bt-7",
		Kind:        "process",
		Title:       "go test ./pkg/foo",
		State:       "done",
		ExitCode:    0,
		TailSummary: "PASS ok pkg/foo 0.4s",
	})
	if err != nil {
		t.Fatal(err)
	}
	r.NoteJobEvent(sessionID, contracthub.HostEventJobFinished, finishedPayload)

	got, ok := r.LastFinishedJob(sessionID)
	if !ok {
		t.Fatal("LastFinishedJob returned false after HostEventJobFinished")
	}
	if got.Handle != "bt-7" || got.State != "done" || got.ExitCode != 0 || got.TailSummary != "PASS ok pkg/foo 0.4s" {
		t.Fatalf("LastFinishedJob = %+v, want bt-7 done exit=0 with summary", got)
	}
}
