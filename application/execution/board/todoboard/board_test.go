package todoboard

import (
	"context"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/kernel/worktable"
)

func TestTodoBoardOnlyProjectsTodoFacts(t *testing.T) {
	board := New("s-1", func() worktable.Limits { return worktable.Limits{} })
	defer board.Close()
	changed, applied, err := board.Apply(context.Background(), Fact{
		Task: dto.TaskRecord{ID: "todo:1", Kind: "todo", Phase: dto.TaskPhaseTasklist, Task: "buy milk"},
	})
	if err != nil || !applied || len(changed.Rows) != 1 || changed.Rows[0].ID != "todo:1" {
		t.Fatalf("todo apply = %+v/%v/%v", changed, applied, err)
	}
	if _, _, err := board.Apply(context.Background(), Fact{
		Task: dto.TaskRecord{ID: "task:1", Kind: "task"},
	}); err == nil {
		t.Fatal("non-todo task was accepted")
	}
}
