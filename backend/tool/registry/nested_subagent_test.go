package registry

import (
	"context"
	"errors"
	"testing"

	"github.com/RedHuang-0622/Seele/types"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestNestedSubagentRejectionIsUniform(t *testing.T) {
	err := NestedSubagentRejectionError("subagents_dispatch")
	if !errors.Is(err, workunit.ErrNestedSubagentForbidden) {
		t.Fatalf("expected error wrapping workunit.ErrNestedSubagentForbidden, got %v", err)
	}
}

func TestSubagentCannotSeeAgentTools(t *testing.T) {
	p := NewPolicy(PolicyDeps{})
	ctx := dto.WithSceneScope(context.Background(), dto.SceneScope{SceneID: "sub-1", Role: dto.RoleSubAgent})
	tools := []types.Tool{
		{Type: "function", Function: types.ToolFunction{Name: "read_file"}},
		{Type: "function", Function: types.ToolFunction{Name: "agent_list"}},
		{Type: "function", Function: types.ToolFunction{Name: "agent_create"}},
		{Type: "function", Function: types.ToolFunction{Name: "subagent_dispatch"}},
		{Type: "function", Function: types.ToolFunction{Name: "goal_plan"}},
	}
	filtered := p.Filter(ctx, tools)
	if len(filtered) != 1 || filtered[0].Function.Name != "read_file" {
		t.Fatalf("expected only read_file visible to subagent, got %+v", filtered)
	}
}
