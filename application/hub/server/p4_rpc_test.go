package server

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestWorkspaceWriteAuditPersistsDecisionContext(t *testing.T) {
	journal := apphub.NewMemoryJournal()
	s := &Server{opts: Options{Journal: journal, Now: func() time.Time { return fixedNow }}}
	seq, err := s.recordWorkspaceAudit(context.Background(), &connState{hello: &helloParams{
		DriverID: "driver-1", Kind: "gui",
	}}, contracthub.WorkspaceWriteParams{
		SessionID: "s-audit", Op: contracthub.WorkspaceWriteOpWriteFile, RelPath: "src/main.go",
	})
	if err != nil {
		t.Fatal(err)
	}
	if seq != 1 {
		t.Fatalf("audit seq = %d, want 1", seq)
	}
	events, err := journal.Tail(context.Background(), "s-audit")
	if err != nil || len(events) != 1 {
		t.Fatalf("audit tail = %+v, %v", events, err)
	}
	var payload contracthub.WorkspaceAuditPayload
	if err := json.Unmarshal(events[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Op != contracthub.WorkspaceWriteOpWriteFile || payload.RelPath != "src/main.go" ||
		payload.DriverID != "driver-1" || payload.DriverKind != "gui" {
		t.Fatalf("audit payload = %+v", payload)
	}
}

func TestWorkspaceWriteRejectsManualTierBeforeOwnerCall(t *testing.T) {
	h := newHarness(t)
	const sessionID = "s-workspace-manual"
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: sessionID, State: contracthub.SessionStateDormant})
	driver := h.dialAndHello()
	host := h.dialAndHello()
	mustRegister(t, host, hostRun(sessionID, 0, fixedNow.Add(-time.Minute)))

	go func() {
		frame, err := host.next(5 * time.Second)
		if err != nil {
			return
		}
		var invoke contracthub.HostInvokeParams
		_ = frame.DecodeParams(&invoke)
		if invoke.Method != apphub.UnitMethodPolicyRead {
			return
		}
		reply, _ := contracthub.NewResultFrame(frame.ID, contracthub.PolicyResult{StringValue: "manual"})
		_ = host.writer.WriteFrame(reply)
	}()
	reply := driver.request(contracthub.MethodWorkspaceWrite, contracthub.WorkspaceWriteParams{
		SessionID: sessionID, Op: contracthub.WorkspaceWriteOpWriteFile, RelPath: "a.txt", Content: "x",
	})
	expectCode(t, reply, contracthub.ErrCodeCapabilityMissing)
	if frame, err := host.next(100 * time.Millisecond); err == nil {
		var invoke contracthub.HostInvokeParams
		_ = frame.DecodeParams(&invoke)
		t.Fatalf("manual tier still reached owner method %q", invoke.Method)
	}
}

func TestWorkspaceWriteTierLadder(t *testing.T) {
	for _, tier := range []string{"edit", "auto", "full"} {
		if !contracthub.WorkspaceWriteAllowedByTier(tier) {
			t.Fatalf("%s should allow workspace writes", tier)
		}
	}
	for _, tier := range []string{"manual", "", "unknown"} {
		if contracthub.WorkspaceWriteAllowedByTier(tier) {
			t.Fatalf("%s should not allow workspace writes", tier)
		}
	}
}

func TestP4RoutesReachRegisteredHost(t *testing.T) {
	h := newHarness(t)
	const sessionID = "s-p4-route"
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: sessionID, State: contracthub.SessionStateDormant})
	driver := h.dialAndHello()
	host := h.dialAndHello()
	mustRegister(t, host, hostRun(sessionID, 0, fixedNow.Add(-time.Minute)))

	cases := []struct {
		method     string
		unitMethod string
		params     any
		result     any
	}{
		{contracthub.MethodWorkspaceWrite, apphub.UnitMethodWorkspaceWrite,
			contracthub.WorkspaceWriteParams{SessionID: sessionID, Op: contracthub.WorkspaceWriteOpCount},
			contracthub.WorkspaceWriteResult{Count: &dto.TreeCount{}}},
		{contracthub.MethodMediaAttach, apphub.UnitMethodMediaAttach,
			contracthub.MediaAttachParams{
				SessionID: sessionID, UploadID: "upload", Finish: true,
				Name: "a.png", MimeType: "image/png", Data: []byte("x"),
			},
			contracthub.MediaAttachResult{UploadID: "upload", Received: 1, Complete: true,
				Image: &dto.ComposerImage{Ref: "r", Name: "a.png"}}},
		{contracthub.MethodMediaResolve, apphub.UnitMethodMediaResolve,
			contracthub.MediaResolveParams{SessionID: sessionID, Refs: []string{"r"}},
			[]dto.ComposerImage{{Ref: "r"}}},
		{contracthub.MethodMediaRead, apphub.UnitMethodMediaRead,
			contracthub.MediaReadParams{SessionID: sessionID, Ref: "r"},
			dto.ComposerImageData{Ref: "r"}},
		{contracthub.MethodWorkItemBoard, apphub.UnitMethodWorkItemBoard,
			contracthub.WorkItemParams{SessionID: sessionID, Op: contracthub.WorkItemOpSessionLive},
			contracthub.WorkItemResult{Live: &dto.TeammateSessionLiveView{}}},
		{contracthub.MethodWorkItemWrite, apphub.UnitMethodWorkItemWrite,
			contracthub.WorkItemParams{SessionID: sessionID, Op: contracthub.WorkItemOpSetStatus, ItemID: "i", Status: "done"},
			contracthub.WorkItemResult{}},
		{contracthub.MethodScheduleList, apphub.UnitMethodScheduleList,
			contracthub.ScheduleParams{SessionID: sessionID, Op: contracthub.ScheduleOpList},
			contracthub.ScheduleResult{}},
		{contracthub.MethodScheduleEdit, apphub.UnitMethodScheduleEdit,
			contracthub.ScheduleParams{SessionID: sessionID, Op: contracthub.ScheduleOpCancel, ID: "job"},
			contracthub.ScheduleResult{}},
	}
	for _, tc := range cases {
		seen := make(chan string, 1)
		go func(tc struct {
			method     string
			unitMethod string
			params     any
			result     any
		}) {
			frame, err := host.next(5 * time.Second)
			if err != nil {
				seen <- "read:" + err.Error()
				return
			}
			var invoke contracthub.HostInvokeParams
			_ = frame.DecodeParams(&invoke)
			if invoke.Method == apphub.UnitMethodPolicyRead {
				policyFrame, policyErr := contracthub.NewResultFrame(frame.ID, contracthub.PolicyResult{
					StringValue: "edit",
				})
				if policyErr == nil {
					_ = host.writer.WriteFrame(policyFrame)
				}
				frame, err = host.next(5 * time.Second)
				if err != nil {
					seen <- "read:" + err.Error()
					return
				}
				_ = frame.DecodeParams(&invoke)
			}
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
		if got := <-seen; got != tc.unitMethod {
			t.Fatalf("%s host.invoke method = %q, want %q", tc.method, got, tc.unitMethod)
		}
	}
}
