package table

import (
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestLifecycleDispatchesTaskSignals(t *testing.T) {
	taskChanges := make(chan dto.TaskRecord, 1)
	stop := make(chan struct{})
	published := make(chan struct {
		taskID    string
		revision  uint64
		requestID string
		sessionID string
	}, 2)

	lifecycle := NewLifecycle(LifecycleDeps{
		TaskChanges: taskChanges,
		Stop:        stop,
		TaskContext: func() (uint64, string, string) { return 7, "request-1", "session-1" },
		PublishTaskChange: func(record dto.TaskRecord, revision uint64, requestID, sessionID string) {
			published <- struct {
				taskID    string
				revision  uint64
				requestID string
				sessionID string
			}{record.ID, revision, requestID, sessionID}
		},
	})
	lifecycle.Start()
	lifecycle.Start() // start-once

	taskChanges <- dto.TaskRecord{ID: "task-1"}
	select {
	case got := <-published:
		if got.taskID != "task-1" || got.revision != 7 || got.requestID != "request-1" || got.sessionID != "session-1" {
			t.Fatalf("task publication = %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("task change did not publish")
	}
	close(stop)
}

func TestLifecycleWithoutSignalsDoesNotStartWorkers(t *testing.T) {
	NewLifecycle(LifecycleDeps{}).Start()
}
