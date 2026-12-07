package server

import (
	"encoding/json"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestWorkspaceSettingsPatchStaysMetadataOnly(t *testing.T) {
	patch := workspaceSettingsPatch(contracthub.WorkspaceWriteParams{
		SessionID: "s-audit", Op: contracthub.WorkspaceWriteOpWriteFile,
		ProjectID: "p-1", Name: "TOKEN", RelPath: "src/main.go",
		Content: "must-not-be-copied",
	})
	if patch["op"] != contracthub.WorkspaceWriteOpWriteFile || patch["project_id"] != "p-1" ||
		patch["name"] != "TOKEN" || patch["rel_path"] != "src/main.go" {
		t.Fatalf("settings patch = %+v", patch)
	}
	for _, key := range []string{"content", "requests", "change"} {
		if _, exists := patch[key]; exists {
			t.Fatalf("settings patch leaked %q: %+v", key, patch)
		}
	}
}

func TestWorkspaceSettingsScopesUseAuthoritativeResultIDs(t *testing.T) {
	created := workspaceSettingsScopes(
		contracthub.WorkspaceWriteParams{
			SessionID: "s-create", Op: contracthub.WorkspaceWriteOpCreate,
			Name: "created",
		},
		contracthub.WorkspaceWriteResult{WorkspaceID: "ws-created"},
		"",
	)
	if len(created) != 1 || created[0] != "ws-created" {
		t.Fatalf("create scopes = %v, want [ws-created]", created)
	}

	batch := workspaceSettingsScopes(
		contracthub.WorkspaceWriteParams{
			SessionID: "s-batch", Op: contracthub.WorkspaceWriteOpCreateBatch,
		},
		contracthub.WorkspaceWriteResult{Created: &dto.WorkspaceCreateBatchResult{
			Workspaces: []dto.WorkspaceCreateResult{{ID: "ws-a"}, {ID: "ws-b"}},
		}},
		"",
	)
	if len(batch) != 2 || batch[0] != "ws-a" || batch[1] != "ws-b" {
		t.Fatalf("batch scopes = %v, want [ws-a ws-b]", batch)
	}
}

func TestWorkspaceUserWriteReachesOwnerWithoutAgentTier(t *testing.T) {
	h := newHarness(t)
	h.server.opts.EventHistory = apphub.NewMemoryJournal()
	const sessionID = "s-workspace-manual"
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: sessionID, State: contracthub.SessionStateDormant})
	driver := h.dialAndHello()
	host := h.dialAndHello()
	mustRegister(t, host, hostRun(sessionID, 0, fixedNow.Add(-time.Minute)))

	seen := make(chan string, 2)
	go func() {
		for {
			frame, err := host.next(5 * time.Second)
			if err != nil {
				seen <- "read:" + err.Error()
				return
			}
			var invoke contracthub.HostInvokeParams
			_ = frame.DecodeParams(&invoke)
			seen <- invoke.Method
			var result any = contracthub.WorkspaceWriteResult{}
			if invoke.Method == apphub.UnitMethodSettingsApply {
				result = dto.SettingsSnapshot{Version: 1, Values: json.RawMessage(`{}`)}
			}
			reply, _ := contracthub.NewResultFrame(frame.ID, result)
			_ = host.writer.WriteFrame(reply)
			if invoke.Method == apphub.UnitMethodSettingsApply {
				return
			}
		}
	}()
	reply := driver.request(contracthub.MethodWorkspaceWrite, contracthub.WorkspaceWriteParams{
		SessionID: sessionID, Op: contracthub.WorkspaceWriteOpBind, WorkspaceID: "ws-a",
	})
	if reply.Failed() {
		t.Fatalf("user workspace action failed: %s", reply.Error.Error())
	}
	for _, want := range []string{apphub.UnitMethodWorkspaceWrite, apphub.UnitMethodSettingsApply} {
		select {
		case method := <-seen:
			if method != want {
				t.Fatalf("host.invoke method = %q, want %q", method, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("workspace.write did not reach %s", want)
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

func TestWorkspaceWriteDoesNotTimeoutWhenSiblingHostStallsSettingsApply(t *testing.T) {
	h := newHarness(t)
	h.server.opts.HostInvokeTimeout = 3 * time.Second
	const targetSession = "s-ws-target"
	const stalledSession = "s-ws-stalled"
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: targetSession, State: contracthub.SessionStateActive})
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: stalledSession, State: contracthub.SessionStateActive})

	driver := h.dialAndHello()
	targetHost := h.dialAndHello()
	stalledHost := h.dialAndHello()
	mustRegister(t, targetHost, hostRun(targetSession, 0, fixedNow.Add(-time.Minute)))
	mustRegister(t, stalledHost, hostRun(stalledSession, 0, fixedNow.Add(-time.Minute)))

	// targetHost replies immediately to workspace.write and settings.apply.
	go func() {
		for {
			frame, err := targetHost.next(5 * time.Second)
			if err != nil {
				return
			}
			var invoke contracthub.HostInvokeParams
			_ = frame.DecodeParams(&invoke)
			var result any = contracthub.WorkspaceWriteResult{WorkspaceID: "ws-bound"}
			if invoke.Method == apphub.UnitMethodSettingsApply {
				result = dto.SettingsSnapshot{Version: 1, Values: json.RawMessage(`{}`)}
			}
			reply, _ := contracthub.NewResultFrame(frame.ID, result)
			_ = targetHost.writer.WriteFrame(reply)
		}
	}()
	// stalledHost intentionally never replies to settings.apply / settings.snapshot.

	started := time.Now()
	reply := driver.request(contracthub.MethodWorkspaceWrite, contracthub.WorkspaceWriteParams{
		SessionID: targetSession, Op: contracthub.WorkspaceWriteOpBind, WorkspaceID: "ws-bound",
	})
	elapsed := time.Since(started)
	if reply.Failed() {
		t.Fatalf("workspace.write failed: %s", reply.Error.Error())
	}
	if elapsed > 2500*time.Millisecond {
		t.Fatalf("workspace.write blocked %s on stalled sibling host settings.apply (want <= 2.5s)", elapsed)
	}
}
