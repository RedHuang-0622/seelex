package conversation

import (
	"context"
	"testing"
)

type noopBatcher struct{}

func (noopBatcher) Flush() error { return nil }

func TestTurnRunnerInterruptDeferPersistsDraftOnce(t *testing.T) {
	flushed := 0
	runner := NewTurnRunner(TurnRunnerDeps{
		WithSessionID:      func(ctx context.Context, _ string) context.Context { return ctx },
		StartDraftSnapshot: func(context.Context, string, string) func() { return func() {} },
		PrepareExecution:   func(string) {},
		ClearReActBudget:   func(string) {},
		Debug:              func(string, ...any) {},
		NewBatchedDeltaSink: func(string) (StreamBatcher, func(string)) {
			return noopBatcher{}, func(string) {}
		},
		Input: NewTurnInput(TurnInputDeps{
			ApplyPrompt:    func(string, string) {},
			PrepareContext: func(sessionID, requestID, modelInput string) (string, error) { return modelInput, nil },
			Normalize:      func(input string) string { return input },
		}),
		FlushDraftOnInterrupt: func(sessionID, requestID string) {
			flushed++
		},
	})

	func() {
		defer func() { _ = recover() }()
		_ = runner.RunWithStream(context.Background(), "sess-defer", "req-1", Request{
			DisplayInput: "hi", ModelInput: "hi",
		}, func(context.Context, string, string, func(string)) (string, error) {
			panic("simulated abrupt abort during turn")
		})
	}()

	if flushed != 1 {
		t.Fatalf("FlushDraftOnInterrupt called %d times on abrupt exit, want 1", flushed)
	}
}
