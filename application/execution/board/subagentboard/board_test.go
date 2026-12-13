package subagentboard

import (
	"context"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/kernel/worktable"
)

func TestSubagentBoardFiltersSubagentTasks(t *testing.T) {
	board := New("s-1", func() worktable.Limits { return worktable.Limits{} })
	defer board.Close()
	changed, applied, err := board.Apply(context.Background(), Fact{
		Tasks: []dto.TaskRecord{
			{ID: "subagent:n1", Kind: "subagent", Phase: dto.TaskPhaseSubagent, Task: "scan"},
			{ID: "task:1", Kind: "task"},
		},
	})
	if err != nil || !applied || len(changed.Rows) != 1 {
		t.Fatalf("apply = %+v/%v/%v", changed, applied, err)
	}
}
