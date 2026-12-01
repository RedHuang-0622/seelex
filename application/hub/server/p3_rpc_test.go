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
			params: contracthub.PolicyParams{SessionID: sessionID, Op: contracthub.PolicyOpSetPermissionProfile, StringValue: "auto_high"},
			result: contracthub.PolicyResult{StringValue: "auto_high"},
		},
		{
			method: contracthub.MethodPolicyRead,
			params: contracthub.PolicyParams{SessionID: sessionID, Op: contracthub.PolicyOpRoleAccount, Role: "impl"},
			result: contracthub.PolicyResult{Account: "impl-1"},
		},
	}
	for _, tc := range cases {
		wantMethods := []string{tc.method}
		if tc.method == contracthub.MethodPolicyWrite {
			wantMethods = append(wantMethods, apphub.UnitMethodSettingsApply)
		}
		seen := make(chan string, len(wantMethods))
		go func(tc struct {
			method string
			params any
			result any
		}) {
			for index := 0; index < len(wantMethods); index++ {
				frame, err := host.next(5 * time.Second)
				if err != nil {
					seen <- "read:" + err.Error()
					return
				}
				var invoke contracthub.HostInvokeParams
				_ = frame.DecodeParams(&invoke)
				seen <- invoke.Method
				result := tc.result
				if invoke.Method == apphub.UnitMethodSettingsApply {
					result = map[string]any{"version": 1, "values": map[string]any{}}
				}
				resultFrame, resultErr := contracthub.NewResultFrame(frame.ID, result)
				if resultErr == nil {
					_ = host.writer.WriteFrame(resultFrame)
				}
			}
		}(tc)
		reply := driver.request(tc.method, tc.params)
		if reply.Failed() {
			t.Fatalf("%s rejected: %+v", tc.method, reply.Error)
		}
		for _, want := range wantMethods {
			if got := <-seen; got != want {
				t.Fatalf("host.invoke method = %q, want %q", got, want)
			}
		}
	}
}

func TestP3PolicyWithoutHostIsExplicit(t *testing.T) {
	h := newHarness(t)
	// 会话先入索引：判据是"会话存在但没活宿主"（不存在走 SESSION_NOT_FOUND）。
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: "s-absent", State: contracthub.SessionStateDormant})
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
	s.publishPolicyChanged("s-policy", contracthub.PolicyOpSetPermissionProfile, "session", "s-policy", 1)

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
		if payload.SessionID != "s-policy" || payload.Op != contracthub.PolicyOpSetPermissionProfile ||
			payload.Scope != "session" || payload.ScopeID != "s-policy" || payload.Version != 1 {
			t.Fatalf("payload = %+v", payload)
		}
		return
	}
}
