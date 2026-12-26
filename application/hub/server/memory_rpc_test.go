package server

import (
	"context"
	"encoding/json"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type stubMemoryDispatcher struct {
	calls []string
}

func (s *stubMemoryDispatcher) Dispatch(_ context.Context, method string, _ json.RawMessage) (any, *contracthub.ProtocolError) {
	s.calls = append(s.calls, method)
	return map[string]any{"method": method, "ok": true}, nil
}

func TestMemoryMethodsExplicitCapabilityMissingWhenUnwired(t *testing.T) {
	h := newHarness(t)
	c := h.dialAndHello()

	methods := []string{
		contracthub.MethodMemoryEnqueue,
		contracthub.MethodMemoryStatus,
		contracthub.MethodMemoryRollback,
		contracthub.MethodMemoryPause,
		contracthub.MethodMemoryResume,
		contracthub.MethodSessionComposerActivity,
	}
	for _, method := range methods {
		reply := c.request(method, map[string]any{})
		expectCode(t, reply, contracthub.ErrCodeCapabilityMissing)
	}
}

func TestMemoryMethodsDispatchWhenWired(t *testing.T) {
	stub := &stubMemoryDispatcher{}
	h := newHarnessWithOptions(t, Options{Index: apphub.NewMemoryIndex(), Memory: stub})
	c := h.dialAndHello()

	methods := []string{
		contracthub.MethodMemoryEnqueue,
		contracthub.MethodMemoryStatus,
		contracthub.MethodMemoryRollback,
		contracthub.MethodMemoryPause,
		contracthub.MethodMemoryResume,
		contracthub.MethodSessionComposerActivity,
	}
	for _, method := range methods {
		reply := c.request(method, map[string]any{})
		if reply.Error != nil {
			t.Fatalf("%s returned unexpected error: %+v", method, reply.Error)
		}
	}
	if len(stub.calls) != len(methods) {
		t.Fatalf("dispatched calls = %d, want %d (%v)", len(stub.calls), len(methods), stub.calls)
	}
}
