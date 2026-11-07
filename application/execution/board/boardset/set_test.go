package boardset

import (
	"context"
	"errors"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/worktable"
)

func TestRegistrySplitsTaskDomainsAndDeduplicates(t *testing.T) {
	registry := NewRegistry(func() worktable.Limits { return worktable.Limits{} })
	defer registry.Close()
	tasks := []dto.TaskRecord{
		{ID: "todo:1", Kind: "todo", Phase: dto.TaskPhaseTasklist, Task: "todo"},
		{ID: "task:1", Kind: "task", Phase: dto.TaskPhaseTask, Task: "task"},
	}
	changed, err := registry.ApplyTasks(context.Background(), "s-1", tasks, nil, nil, 3, 2, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 2 {
		t.Fatalf("changes = %+v", changed)
	}
	if changed[0].Board != model.BoardTodo || len(changed[0].Rows) != 1 ||
		changed[0].Rows[0].ID != "todo:1" {
		t.Fatalf("todo change = %+v", changed[0])
	}
	if changed[1].Board != model.BoardTask || len(changed[1].Rows) != 1 ||
		changed[1].Rows[0].ID != "task:1" {
		t.Fatalf("task change = %+v", changed[1])
	}
	for _, board := range changed {
		if board.ActiveSeq != 3 || board.PersistedSeq != 2 {
			t.Fatalf("initial watermarks = %+v", board)
		}
	}
	watermark, err := registry.ApplyTasks(context.Background(), "s-1", tasks, nil, nil, 4, 4, 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(watermark) != 2 {
		t.Fatalf("durable watermark advance must publish affected boards: %+v", watermark)
	}
	for _, board := range watermark {
		if board.ActiveSeq != 4 || board.PersistedSeq != 4 || len(board.Rows) != 0 {
			t.Fatalf("watermark-only change = %+v", board)
		}
	}
	if duplicate, err := registry.ApplyTasks(context.Background(), "s-1", tasks, nil, nil, 4, 4, 4); err != nil || len(duplicate) != 0 {
		t.Fatalf("exact replay published %+v", duplicate)
	}
	for _, kind := range []model.BoardKind{model.BoardTodo, model.BoardTask} {
		snapshot, err := registry.Snapshot(context.Background(), "s-1", kind)
		if err != nil || snapshot.PersistedSeq != 4 {
			t.Fatalf("%s snapshot watermark = %+v/%v", kind, snapshot, err)
		}
	}
}

func TestApplyTasksTreatsNilSourcesAsAnEmptyReset(t *testing.T) {
	registry := NewRegistry(func() worktable.Limits { return worktable.Limits{} })
	defer registry.Close()

	changes, err := registry.ApplyTasks(context.Background(), "s-empty", nil, nil, nil, 1, 0, 1)
	if err != nil {
		t.Fatalf("ApplyTasks(nil sources): %v", err)
	}
	if len(changes) != 2 || changes[0].Board != model.BoardTodo || len(changes[0].Rows) != 0 ||
		changes[1].Board != model.BoardTask || len(changes[1].Rows) != 0 {
		t.Fatalf("empty source reset = %+v", changes)
	}
}

func TestRegistryTeamworkAndSubagentStayIndependent(t *testing.T) {
	registry := NewRegistry(func() worktable.Limits { return worktable.Limits{} })
	defer registry.Close()
	sub, err := registry.ApplySubagents(context.Background(), "s-1",
		[]dto.SubAgentTreeNode{{ID: "n1", Goal: "scan"}},
		[]dto.TaskRecord{{ID: "subagent:n1", Kind: "subagent", Phase: dto.TaskPhaseSubagent}},
		2, 1, 2,
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(sub) != 1 || sub[0].Board != model.BoardSubagent {
		t.Fatalf("subagent changes = %+v", sub)
	}
	team, err := registry.ApplyTeamwork(context.Background(), "s-1",
		&dto.TeamworkBoardView{TeamID: "team-1"}, 4, 3, 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(team) != 1 || team[0].Board != model.BoardTeamwork {
		t.Fatalf("teamwork changes = %+v", team)
	}
	if len(team[0].Rows) != 0 || len(team[0].Payload) == 0 {
		t.Fatalf("teamwork payload = %+v", team[0])
	}
}

func TestRegistryReportsClosedInsteadOfRecreatingActors(t *testing.T) {
	registry := NewRegistry(func() worktable.Limits { return worktable.Limits{} })
	registry.Close()
	if _, err := registry.ApplyTasks(context.Background(), "s-closed", nil, nil, nil, 1, 1, 1); !errors.Is(err, ErrBoardClosed) {
		t.Fatalf("ApplyTasks after Close error = %v, want ErrBoardClosed", err)
	}
	if _, err := registry.Snapshot(context.Background(), "s-closed", model.BoardTodo); !errors.Is(err, ErrBoardClosed) {
		t.Fatalf("Snapshot after Close error = %v, want ErrBoardClosed", err)
	}
}
