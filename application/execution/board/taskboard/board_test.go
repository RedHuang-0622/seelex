package taskboard

import (
	"context"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/kernel/worktable"
)

func TestTaskBoardExcludesTodoAndSubagentRows(t *testing.T) {
	board := New("s-1", func() worktable.Limits { return worktable.Limits{} })
	defer board.Close()
	changed, applied, err := board.Apply(context.Background(), Fact{
		Tasks: []dto.TaskRecord{
			{ID: "task:1", Kind: "task", Phase: dto.TaskPhaseTask, Task: "task"},
			{ID: "todo:1", Kind: "todo", Phase: dto.TaskPhaseTasklist, Task: "todo"},
			{ID: "subagent:1", Kind: "subagent", Phase: dto.TaskPhaseSubagent, Task: "sub"},
		},
		AsyncRuns: []dto.AsyncRunRecord{{
			Handle: "a1", Kind: "process", State: dto.AsyncStateRunning, SessionID: "s-1",
		}},
	})
	if err != nil || !applied {
		t.Fatalf("apply = %+v/%v/%v", changed, applied, err)
	}
	if len(changed.Rows) != 2 || changed.Rows[0].ID != "task:1" || changed.Rows[1].ID != "async:a1" {
		t.Fatalf("rows = %+v", changed.Rows)
	}
}
