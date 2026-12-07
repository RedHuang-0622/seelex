package assemble

import (
	"context"
	"strings"
	"testing"

	"github.com/RedHuang-0622/Seele/jobs"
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

	_, err = executeSubagentManage(context.Background(), mgr, `{"op":"fetch","handle":"bt-2"}`)
	if err == nil {
		t.Fatal("expected cross-table error when passing bt-2 to subagent_manage")
	}
	if !strings.Contains(err.Error(), "does not belong to subagent table") || !strings.Contains(err.Error(), "bg_job_manage") {
		t.Fatalf("cross-table error %q must identify wrong table and point to bg_job_manage", err.Error())
	}
}
