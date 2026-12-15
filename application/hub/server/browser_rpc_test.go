package server

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type recordingBrowserActionHandler struct {
	calls atomic.Int32
	err   error
}

func (h *recordingBrowserActionHandler) HandleBrowserAction(_ context.Context, _ contracthub.BrowserActionParams) (contracthub.BrowserActionResult, error) {
	h.calls.Add(1)
	return contracthub.BrowserActionResult{}, h.err
}

func TestBrowserActionHandoffWithSessionIDRoutesToRegisteredHost(t *testing.T) {
	index := apphub.NewMemoryIndex()
	leases := apphub.NewMemoryLeases()
	fallback := &recordingBrowserActionHandler{err: errors.New("fallback must not run")}
	h := newHarnessWithOptions(t, Options{Index: index, Leases: leases, BrowserActions: fallback})
	const sessionID = "s-browser-handoff"
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: sessionID, State: contracthub.SessionStateDormant})

	driver := h.dialAndHello()
	host := h.dialAndHello()
	mustRegister(t, host, hostRun(sessionID, 0, fixedNow.Add(-time.Minute)))

	for _, decision := range []string{"resume", "abort"} {
		seen := make(chan contracthub.HostInvokeParams, 1)
		go func() {
			frame, err := host.next(5 * time.Second)
			if err != nil {
				seen <- contracthub.HostInvokeParams{Method: "read:" + err.Error()}
				return
			}
			var invoke contracthub.HostInvokeParams
			_ = frame.DecodeParams(&invoke)
			seen <- invoke
			reply, writeErr := contracthub.NewResultFrame(frame.ID, contracthub.BrowserActionResult{})
			if writeErr == nil {
				_ = host.writer.WriteFrame(reply)
			}
		}()

		reply := driver.request(contracthub.MethodBrowserAction, contracthub.BrowserActionParams{
			Action:    contracthub.BrowserActionHandoff,
			SessionID: sessionID,
			RequestID: "req-" + decision,
			Decision:  decision,
		})
		if reply.Failed() {
			t.Fatalf("browser.action(handoff %s) rejected: %+v", decision, reply.Error)
		}
		invoke := <-seen
		if invoke.Method != apphub.UnitMethodBrowserAction {
			t.Fatalf("host.invoke method = %q, want %q", invoke.Method, apphub.UnitMethodBrowserAction)
		}
		var params contracthub.BrowserActionParams
		if err := json.Unmarshal(invoke.Params, &params); err != nil {
			t.Fatalf("decode host.invoke params: %v", err)
		}
		if params.Action != contracthub.BrowserActionHandoff || params.SessionID != sessionID ||
			params.RequestID != "req-"+decision || params.Decision != decision {
			t.Fatalf("host.invoke params = %+v", params)
		}
	}
	if calls := fallback.calls.Load(); calls != 0 {
		t.Fatalf("带 SessionID 的 handoff 不得落到板侧兜底（fallback calls=%d）", calls)
	}
}
