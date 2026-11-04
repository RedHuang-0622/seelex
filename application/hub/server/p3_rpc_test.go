package server

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestP3PolicyRoutesReachRegisteredHost(t *testing.T) {
	h := newHarness(t)
	const sessionID = "s-p3-route"
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: sessionID, State: contracthub.SessionStateDormant})
	driver := h.dialAndHello()
	host := h.dialAndHello()
	mustRegister(t, host, hostRun(sessionID, 0, fixedNow.Add(-time.Minute)))

	cases := []struct {
		method string
		params any
		result any
	}{
		{
			method: contracthub.MethodPolicyRead,
			params: contracthub.PolicyParams{SessionID: sessionID, Op: contracthub.PolicyOpSessionReleaseWindow},
			result: contracthub.PolicyResult{IntValue: 3},
		},
		{
			method: contracthub.MethodPolicyWrite,
			params: contracthub.PolicyParams{SessionID: sessionID, Op: contracthub.PolicyOpSetPermissionTier, StringValue: "edit"},
			result: contracthub.PolicyResult{StringValue: "edit"},
		},
		{
			method: contracthub.MethodPolicyRead,
			params: contracthub.PolicyParams{SessionID: sessionID, Op: contracthub.PolicyOpRolePermissionVector, Role: "impl"},
			result: contracthub.PolicyResult{Strings: []string{"read"}},
		},
	}
	for _, tc := range cases {
		seen := make(chan string, 1)
		go func(tc struct {
			method string
			params any
			result any
		}) {
			frame, err := host.next(5 * time.Second)
			if err != nil {
				seen <- "read:" + err.Error()
				return
			}
			var invoke contracthub.HostInvokeParams
			_ = frame.DecodeParams(&invoke)
			seen <- invoke.Method
			resultFrame, resultErr := contracthub.NewResultFrame(frame.ID, tc.result)
			if resultErr == nil {
				_ = host.writer.WriteFrame(resultFrame)
			}
		}(tc)
		reply := driver.request(tc.method, tc.params)
		if reply.Failed() {
			t.Fatalf("%s rejected: %+v", tc.method, reply.Error)
		}
		if got := <-seen; got != tc.method {
			t.Fatalf("host.invoke method = %q, want %q", got, tc.method)
		}
	}
}

func TestP3PolicyWithoutHostIsExplicit(t *testing.T) {
	h := newHarness(t)
	driver := h.dialAndHello()
	reply := driver.request(contracthub.MethodPolicyRead, contracthub.PolicyParams{
		SessionID: "s-absent", Op: contracthub.PolicyOpSessionReleaseWindow,
	})
	expectCode(t, reply, contracthub.ErrCodeHostUnreachable)
}

var _ = apphub.UnitMethodPolicyRead

func TestPolicyWritePublishesChangedNotification(t *testing.T) {
	fanout := apphub.NewFanout(apphub.FanoutOptions{Now: func() time.Time { return fixedNow }})
	sub, err := fanout.Register(context.Background(), contracthub.Observation{
		ObserverID: "policy-observer", DriverID: "gui", Kind: "gui",
		QueueCap: 8, Filter: contracthub.ObservationFilter{SessionIDs: []string{"s-policy"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sub.Close() })
	s := &Server{opts: Options{Push: fanout, Now: func() time.Time { return fixedNow }}}
	s.publishPolicyChanged("s-policy", contracthub.PolicyOpSetPermissionTier)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for {
		frame, err := sub.Next(ctx)
		if err != nil {
			t.Fatal(err)
		}
		params, ok := frame.Params.(apphub.EventParams)
		if !ok || params.Kind != contracthub.MethodPolicyChanged {
			continue
		}
		var payload contracthub.PolicyChangedPayload
		if err := json.Unmarshal(params.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		if payload.SessionID != "s-policy" || payload.Op != contracthub.PolicyOpSetPermissionTier {
			t.Fatalf("payload = %+v", payload)
		}
		return
	}
}
