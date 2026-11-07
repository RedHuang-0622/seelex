package subagentboard

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/kernel/worktable"
)

func TestSubagentBoardSeparatesRowsAndTreePayload(t *testing.T) {
	board := New("s-1", func() worktable.Limits { return worktable.Limits{} })
	defer board.Close()
	changed, applied, err := board.Apply(context.Background(), Fact{
		Tree: []dto.SubAgentTreeNode{{ID: "n1", Goal: "scan"}},
		Tasks: []dto.TaskRecord{
			{ID: "subagent:n1", Kind: "subagent", Phase: dto.TaskPhaseSubagent, Task: "scan"},
			{ID: "task:1", Kind: "task"},
		},
	})
	if err != nil || !applied || len(changed.Rows) != 1 {
		t.Fatalf("apply = %+v/%v/%v", changed, applied, err)
	}
	var tree []dto.SubAgentTreeNode
	if err := json.Unmarshal(changed.Payload, &tree); err != nil || len(tree) != 1 || tree[0].ID != "n1" {
		t.Fatalf("tree payload = %s err=%v", changed.Payload, err)
	}
}
