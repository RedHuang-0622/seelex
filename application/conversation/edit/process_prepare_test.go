package edit

import (
	"context"
	"sync"
	"testing"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

func TestPrepareReturnsForkPlanWithoutWritingOrSubmitting(t *testing.T) {
	var lock sync.Mutex
	forkCalls := 0
	application := NewProcess(ProcessDeps{
		Resolve: func(parentID string, targetSeq uint64) (protocol.TranscriptEvent, uint64, uint64, error) {
			return protocol.TranscriptEvent{Seq: targetSeq, MessageID: "m-user", Role: "user"}, 6, 9, nil
		},
		Validate: func(parentID string, parentRevision, expectedRevision, targetSeq uint64) error {
			return nil
		},
		TransitionForKey: func(string) sync.Locker { return &lock },
		Fork: func(string, protocol.ForkRequest) (string, error) {
			forkCalls++
			return "child", nil
		},
		Resume: func(string) error {
			t.Fatal("prepare must not switch sessions")
			return nil
		},
		Submit: func(context.Context, string, string) error {
			t.Fatal("prepare must not submit the edited input")
			return nil
		},
		Rollback: func(string, string, error) error {
			t.Fatal("prepare must not need rollback")
			return nil
		},
	})

	result, err := application.Prepare("parent", protocol.EditUserMessageForkRequest{
		TargetEventSeq: 3, NewText: "edited", ExpectedRevision: 9,
	})
	if err != nil {
		t.Fatal(err)
	}
	if forkCalls != 0 {
		t.Fatalf("prepare wrote %d children; it must only return the plan", forkCalls)
	}
	if result.ForkPoint != 6 || result.ForkRequest == nil ||
		result.ForkRequest.EventSeq != 6 ||
		result.ForkRequest.SourceEventSeq != 3 ||
		result.ForkRequest.SourceMessageID != "m-user" ||
		result.ForkRequest.ExpectedEventSeq != 9 {
		t.Fatalf("prepared plan = %+v request=%+v", result, result.ForkRequest)
	}
}
