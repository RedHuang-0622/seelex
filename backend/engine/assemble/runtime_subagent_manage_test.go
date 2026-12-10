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

func TestSubagentsSchemaNonBlockingAndCrossTableRejection(t *testing.T) {
	props, ok := subagentsListSchema()["properties"].(map[string]interface{})
	if !ok {
		t.Fatal("subagents_list schema missing properties")
	}
	if _, exists := props["wait_ms"]; exists {
		t.Fatal("subagents_list schema must not expose blocking wait_ms")
	}
	desc := subagentsListDescription()
	for _, needle := range []string{"never waits", "read-only", "interrupted"} {
		if !strings.Contains(desc, needle) {
			t.Fatalf("subagents_list description %q missing %q", desc, needle)
		}
	}

	mgr, err := jobs.New(jobs.WithNamer(teamworkJobNamer{}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close(context.Background()) })

	_, err = executeSubagentManage(context.Background(), mgr, nil, subagentManageHooks{}, `{"op":"fetch","handle":"bt-2"}`)
	if err == nil {
		t.Fatal("expected cross-table error when passing bt-2 to the subagents management surface")
	}
	if !strings.Contains(err.Error(), "does not belong to subagent table") || !strings.Contains(err.Error(), "job_*") {
		t.Fatalf("cross-table error %q must identify wrong table and point to job_*", err.Error())
	}
}

func TestSubagentsVerbsUnifyTeamworkAndForkSubagentHandles(t *testing.T) {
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

	// 2. Register a running fork subagent job (bs-*) to test kill + settle.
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

	// 4. subagents_list with no handle lists BOTH bteam-* and bs-* jobs.
	obsAllRaw, err := r.Agent().DirectDispatch(ctx, SubagentsListToolName, `{}`)
	if err != nil {
		t.Fatalf("subagents_list all: %v", err)
	}
	var obsAll subagentManageResponse
	if err := json.Unmarshal([]byte(obsAllRaw), &obsAll); err != nil {
		t.Fatalf("unmarshal list all: %v (%q)", err, obsAllRaw)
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
		t.Fatalf("list all must include both bteam (%s=%v) and bs (%s=%v): %+v",
			bteamHandle, foundBteam, bsHandle, foundBs, obsAll.Jobs)
	}

	// 5. subagents_output with consume=false on a bs-* handle peeks without retiring.
	obsBsRaw, err := r.Agent().DirectDispatch(ctx, SubagentsOutputToolName, `{"handle":"`+bsHandle+`"}`)
	if err != nil {
		t.Fatalf("subagents_output %s: %v", bsHandle, err)
	}
	if !strings.Contains(obsBsRaw, bsHandle) {
		t.Fatalf("subagents_output %s missing handle: %q", bsHandle, obsBsRaw)
	}

	// 6. subagents_output with consume=true returns output and retires terminal job.
	fetchBsRaw, err := r.Agent().DirectDispatch(ctx, SubagentsOutputToolName, `{"handle":"`+bsHandle+`","consume":true}`)
	if err != nil {
		t.Fatalf("subagents_output consume %s: %v", bsHandle, err)
	}
	if !strings.Contains(fetchBsRaw, "fork audit findings") {
		t.Fatalf("subagents_output %s missing output: %q", bsHandle, fetchBsRaw)
	}

	// 7. subagents_kill on running bs-* cancels it; subagents_settle then retires it.
	if _, err := r.Agent().DirectDispatch(ctx, SubagentsKillToolName, `{"handle":"`+bsRunning+`"}`); err != nil {
		t.Fatalf("subagents_kill %s: %v", bsRunning, err)
	}
	if !killed {
		t.Fatalf("kill %s did not invoke cancel func", bsRunning)
	}
	r.scopedTools.CompleteJob(bsRunning, dto.AsyncStateKilled)
	if _, err := r.Agent().DirectDispatch(ctx, SubagentsSettleToolName, `{"handle":"`+bsRunning+`"}`); err != nil {
		t.Fatalf("subagents_settle %s: %v", bsRunning, err)
	}
}
