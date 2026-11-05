package edit

import (
	"context"
	"fmt"
	"sync"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// ProcessDeps supplies target, validation and session callbacks.
type ProcessDeps struct {
	Resolve          func(parentID string, targetSeq uint64) (protocol.TranscriptEvent, uint64, uint64, error)
	Validate         func(parentID string, parentRevision, expectedRevision, targetSeq uint64) error
	TransitionForKey func(sessionID string) sync.Locker
	Fork             func(parentID string, request protocol.ForkRequest) (string, error)
	Resume           func(childID string) error
	Submit           func(ctx context.Context, childID, text string) error
	Rollback         func(parentID, childID string, cause error) error
}

// ProcessApplication owns atomic edit-and-fork child orchestration.
type ProcessApplication struct {
	deps ProcessDeps
}

// NewProcess constructs the edit/fork process.
func NewProcess(deps ProcessDeps) *ProcessApplication {
	return &ProcessApplication{deps: deps}
}

// Run resolves, validates, forks, resumes, submits and rolls back on failure.
func (application *ProcessApplication) Run(ctx context.Context, parentID string, request protocol.EditUserMessageForkRequest) (protocol.EditUserMessageForkResult, error) {
	forkRequest, err := application.plan(parentID, request)
	if err != nil {
		return protocol.EditUserMessageForkResult{}, err
	}
	transition := application.deps.TransitionForKey(parentID)
	transition.Lock()
	childID, err := application.deps.Fork(parentID, forkRequest)
	transition.Unlock()
	if err != nil {
		return protocol.EditUserMessageForkResult{}, err
	}
	if err := application.deps.Resume(childID); err != nil {
		return protocol.EditUserMessageForkResult{}, application.deps.Rollback(
			parentID, childID, fmt.Errorf("切换编辑分支失败: %w", err),
		)
	}
	if err := application.deps.Submit(ctx, childID, request.NewText); err != nil {
		return protocol.EditUserMessageForkResult{}, application.deps.Rollback(
			parentID, childID, fmt.Errorf("提交编辑后的输入失败: %w", err),
		)
	}
	return protocol.EditUserMessageForkResult{ChildSessionID: childID, ForkPoint: forkRequest.EventSeq}, nil
}

// Prepare returns the resolved fork plan without writing a child or switching
// sessions. Split hosts use it while the hub owns child creation.
func (application *ProcessApplication) Prepare(parentID string, request protocol.EditUserMessageForkRequest) (protocol.EditUserMessageForkResult, error) {
	forkRequest, err := application.plan(parentID, request)
	if err != nil {
		return protocol.EditUserMessageForkResult{}, err
	}
	return protocol.EditUserMessageForkResult{
		ForkPoint:   forkRequest.EventSeq,
		ForkRequest: &forkRequest,
	}, nil
}

func (application *ProcessApplication) plan(parentID string, request protocol.EditUserMessageForkRequest) (protocol.ForkRequest, error) {
	target, cut, parentRevision, err := application.deps.Resolve(parentID, request.TargetEventSeq)
	if err != nil {
		return protocol.ForkRequest{}, err
	}
	if err := application.deps.Validate(parentID, parentRevision, request.ExpectedRevision, request.TargetEventSeq); err != nil {
		return protocol.ForkRequest{}, err
	}
	return protocol.ForkRequest{
		EventSeq: cut, SourceEventSeq: target.Seq, SourceMessageID: target.MessageID,
		ExpectedEventSeq: request.ExpectedRevision,
	}, nil
}
