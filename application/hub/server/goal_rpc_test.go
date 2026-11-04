package server

import (
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestGoalControlRoutesToRegisteredHost(t *testing.T) {
	h := newHarness(t)
	const sessionID = "s-goal-route"
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: sessionID, State: contracthub.SessionStateDormant})

	driver := h.dialAndHello()
	noHost := driver.request(contracthub.MethodGoalPause, contracthub.GoalControlParams{SessionID: sessionID})
	expectCode(t, noHost, contracthub.ErrCodeHostUnreachable)

	host := h.dialAndHello()
	mustRegister(t, host, hostRun(sessionID, 0, fixedNow.Add(-time.Minute)))

	seen := make(chan contracthub.HostInvokeParams, 2)
	go func() {
		frame, err := host.next(5 * time.Second)
		if err != nil {
			return
		}
		var invoke contracthub.HostInvokeParams
		_ = frame.DecodeParams(&invoke)
		seen <- invoke
		resultFrame, resultErr := contracthub.NewResultFrame(frame.ID, contracthub.GoalControlResult{
			SessionID: sessionID, Action: "pause", Accepted: true,
		})
		if resultErr == nil {
			_ = host.writer.WriteFrame(resultFrame)
		}
	}()
	reply := driver.request(contracthub.MethodGoalPause, contracthub.GoalControlParams{SessionID: sessionID})
	if reply.Failed() {
		t.Fatalf("goal.pause rejected: %+v", reply.Error)
	}
	if invoke := <-seen; invoke.Method != apphub.UnitMethodGoalPause {
		t.Fatalf("host.invoke method = %q", invoke.Method)
	}
}

func TestGoalControlPreservesHostMethodNotImplemented(t *testing.T) {
	h := newHarness(t)
	const sessionID = "s-goal-missing"
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: sessionID, State: contracthub.SessionStateDormant})
	driver := h.dialAndHello()
	host := h.dialAndHello()
	mustRegister(t, host, hostRun(sessionID, 0, fixedNow.Add(-time.Minute)))

	go func() {
		frame, err := host.next(5 * time.Second)
		if err != nil {
			return
		}
		_ = host.writer.WriteFrame(contracthub.NewErrorFrame(frame.ID, &contracthub.ProtocolError{
			Code:    LocalCodeMethodNotImplemented,
			Message: "goal handler not registered",
		}))
	}()
	reply := driver.request(contracthub.MethodGoalContinue, contracthub.GoalControlParams{SessionID: sessionID})
	expectCode(t, reply, LocalCodeMethodNotImplemented)
}
