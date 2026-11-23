package teamwork

import (
	"context"
	"testing"
	"time"
)

type blockingWorkspaceStub struct {
	started chan struct{}
	release chan struct{}
}

func (b *blockingWorkspaceStub) BindWorkspace(_ context.Context, binding WorkspaceBinding) (WorkspaceBinding, error) {
	close(b.started)
	<-b.release
	return binding, nil
}
func (b *blockingWorkspaceStub) ReleaseWorkspaceItem(context.Context, WorkspaceBinding) error {
	return nil
}
func (b *blockingWorkspaceStub) MergeWorkspace(context.Context, WorkspaceBinding) error {
	return nil
}

func TestDispatchDoesNotHoldPlanLockDuringSpawn(t *testing.T) {
	fixture := newFixture(t, 6)
	ctx := context.Background()
	if err := fixture.coordinator.SetPlan(ctx, vmodelPlan()); err != nil {
		t.Fatalf("SetPlan: %v", err)
	}

	blocker := &blockingWorkspaceStub{started: make(chan struct{}), release: make(chan struct{})}
	fixture.coordinator.spaces = blocker

	errCh := make(chan error, 1)
	go func() {
		_, err := fixture.coordinator.Dispatch(ctx, "pm", "slow spawn task")
		errCh <- err
	}()

	select {
	case <-blocker.started:
	case <-time.After(2 * time.Second):
		t.Fatal("Dispatch did not reach BindWorkspace")
	}

	// While BindWorkspace/spawn is blocked, acquiring planLock must succeed immediately.
	lockAcquired := make(chan struct{})
	go func() {
		fixture.coordinator.lockPlan()
		fixture.coordinator.unlockPlan()
		close(lockAcquired)
	}()

	select {
	case <-lockAcquired:
	case <-time.After(300 * time.Millisecond):
		close(blocker.release)
		t.Fatal("planLock is still held during BindWorkspace/spawn!")
	}
	close(blocker.release)
	if err := <-errCh; err != nil {
		t.Fatalf("Dispatch returned error: %v", err)
	}
}
