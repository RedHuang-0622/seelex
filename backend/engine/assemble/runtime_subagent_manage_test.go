package assemble

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/RedHuang-0622/Seele/jobs"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/contract/dto"
	seetelemetry "github.com/RedHuang-0622/seelex/internal/telemetry"
)

func TestSubagentManageSchemaNonBlockingAndCrossTableRejection(t *testing.T) {
	props, ok := subagentManageSchema()["properties"].(map[string]interface{})
	if !ok {
		t.Fatal("subagent_manage schema missing properties")
	}
	if _, exists := props["wait_ms"]; exists {
		t.Fatal("subagent_manage schema must not expose blocking wait_ms")
	}
	desc := subagentManageDescription()
	for _, needle := range []string{"non-blocking", "review", "subagent_accept", "bg_job_manage"} {
		if !strings.Contains(desc, needle) {
			t.Fatalf("subagent_manage description %q missing %q", desc, needle)
		}
	}

	mgr, err := jobs.New(jobs.WithNamer(teamworkJobNamer{}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close(context.Background()) })

	_, err = executeSubagentManage(context.Background(), mgr, nil, `{"op":"fetch","handle":"bt-2"}`)
	if err == nil {
		t.Fatal("expected cross-table error when passing bt-2 to subagent_manage")
	}
	if !strings.Contains(err.Error(), "does not belong to subagent table") || !strings.Contains(err.Error(), "bg_job_manage") {
		t.Fatalf("cross-table error %q must identify wrong table and point to bg_job_manage", err.Error())
	}
}

func TestSubagentManageUnifiesTeamworkAndForkSubagentHandles(t *testing.T) {
	r := newTestRuntime(t)
	defer r.Shutdown()
	r.limits.AsyncExec.Enabled = true
	if err := r.SetTeamworkBackend(teamworkTestBackend(&memPlanStore{}, "s-unify")); err != nil {
		t.Fatalf("SetTeamworkBackend: %v", err)
	}
	r.RegisterBuiltins()

	ctx := seetelemetry.WithSessionID(context.Background(), "s-unify")

	// 1. Register a fork subagent job (bs-*) on router.
	bsHandle, err := r.scopedTools.AddSubagentJob(toolreg.JobSpec{
		SessionID: "s-unify",
		Title:     "fork worker audit",
		Command:   "audit",
	}, func() {})
	if err != nil {
		t.Fatalf("AddSubagentJob: %v", err)
	}
	if err := r.scopedTools.NoteJob(bsHandle, "fork audit findings\n"); err != nil {
		t.Fatalf("NoteJob: %v", err)
	}
	r.scopedTools.CompleteJob(bsHandle, dto.AsyncStateDone)

	// 2. Register a running fork subagent job (bs-*) to test kill + done.
	killed := false
	bsRunning, err := r.scopedTools.AddSubagentJob(toolreg.JobSpec{
		SessionID: "s-unify",
		Title:     "fork worker running",
		Command:   "long-audit",
	}, func() { killed = true })
	if err != nil {
		t.Fatalf("AddSubagentJob(running): %v", err)
	}

	// 3. Register a teamwork subagent job (bteam-*) on teamworkJobs.
	bteamHandleObj, err := r.teamworkJobs.Declare(ctx, jobs.Spec{
		Kind:        "teammate",
		Description: "teamwork worker",
		Scope:       jobs.Scope{Session: "s-unify"},
	})
	if err != nil {
		t.Fatalf("teamworkJobs.Declare: %v", err)
	}
	bteamHandle := string(bteamHandleObj)

	// 4. op=observe with no handle lists BOTH bteam-* and bs-* jobs.
	obsAllRaw, err := r.Agent().DirectDispatch(ctx, SubagentManageToolName, `{"op":"observe"}`)
	if err != nil {
		t.Fatalf("subagent_manage observe all: %v", err)
	}
	var obsAll subagentManageResponse
	if err := json.Unmarshal([]byte(obsAllRaw), &obsAll); err != nil {
		t.Fatalf("unmarshal observe all: %v (%q)", err, obsAllRaw)
	}
	foundBteam, foundBs := false, false
	for _, j := range obsAll.Jobs {
		if string(j.Handle) == bteamHandle {
			foundBteam = true
		}
		if string(j.Handle) == bsHandle {
			foundBs = true
		}
	}
	if !foundBteam || !foundBs {
		t.Fatalf("observe all must include both bteam (%s=%v) and bs (%s=%v): %+v",
			bteamHandle, foundBteam, bsHandle, foundBs, obsAll.Jobs)
	}

	// 5. op=observe on bs-* handle succeeds.
	obsBsRaw, err := r.Agent().DirectDispatch(ctx, SubagentManageToolName, `{"op":"observe","handle":"`+bsHandle+`"}`)
	if err != nil {
		t.Fatalf("subagent_manage observe %s: %v", bsHandle, err)
	}
	if !strings.Contains(obsBsRaw, bsHandle) {
		t.Fatalf("observe %s missing handle: %q", bsHandle, obsBsRaw)
	}

	// 6. op=fetch on bs-* handle returns output and retires terminal job.
	fetchBsRaw, err := r.Agent().DirectDispatch(ctx, SubagentManageToolName, `{"op":"fetch","handle":"`+bsHandle+`"}`)
	if err != nil {
		t.Fatalf("subagent_manage fetch %s: %v", bsHandle, err)
	}
	if !strings.Contains(fetchBsRaw, "fork audit findings") {
		t.Fatalf("fetch %s missing output: %q", bsHandle, fetchBsRaw)
	}

	// 7. op=kill on running bs-* cancels it; then CompleteJob + op=done retires it.
	if _, err := r.Agent().DirectDispatch(ctx, SubagentManageToolName, `{"op":"kill","handle":"`+bsRunning+`"}`); err != nil {
		t.Fatalf("subagent_manage kill %s: %v", bsRunning, err)
	}
	if !killed {
		t.Fatalf("kill %s did not invoke cancel func", bsRunning)
	}
	r.scopedTools.CompleteJob(bsRunning, dto.AsyncStateKilled)
	if _, err := r.Agent().DirectDispatch(ctx, SubagentManageToolName, `{"op":"done","handle":"`+bsRunning+`"}`); err != nil {
		t.Fatalf("subagent_manage done %s: %v", bsRunning, err)
	}
}
