package todoboard

import (
	"context"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/application/execution/board/foundation"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/worktable"
)

// Fact is one todo-domain task change.
type Fact struct {
	Task            dto.TaskRecord
	Tasks           []dto.TaskRecord
	Remove          bool
	IdempotencyKey  string
	SourceSeq       uint64
	PersistedSeq    uint64
	CauseSeq        uint64
	CauseToolCallID string
}

// Board owns the todo-only projection.
type Board struct {
	actor *foundation.Actor[Fact]
}

// New constructs a todo board.
func New(sessionID string, limits func() worktable.Limits) *Board {
	var board *Board
	apply := func(_ *foundation.State, fact Fact) (foundation.Change, error) {
		if fact.Tasks != nil {
			rows := make([]model.WorkItem, 0)
			for _, task := range fact.Tasks {
				if task.Kind == "todo" {
					rows = append(rows, worktable.TaskRecordToWorkItem(task, board.limits(limits)))
				}
			}
			return foundation.Change{
				Mutation: model.BoardMutationReset, Rows: rows,
				ActiveSeq: fact.SourceSeq, PersistedSeq: fact.PersistedSeq,
				CauseSeq: fact.CauseSeq, CauseToolCallID: fact.CauseToolCallID,
			}, nil
		}
		if strings.TrimSpace(fact.Task.Kind) != "todo" {
			return foundation.Change{}, fmt.Errorf("todoboard: task %q kind=%q is not todo", fact.Task.ID, fact.Task.Kind)
		}
		row := worktable.TaskRecordToWorkItem(fact.Task, board.limits(limits))
		mutation := model.BoardMutationUpsert
		if fact.Remove {
			mutation = model.BoardMutationRemove
		}
		return foundation.Change{
			Mutation: mutation, Rows: []model.WorkItem{row}, BatchID: fact.Task.BatchID,
			ActiveSeq: fact.SourceSeq, PersistedSeq: fact.PersistedSeq,
			CauseSeq: fact.CauseSeq, CauseToolCallID: fact.CauseToolCallID,
		}, nil
	}
	board = &Board{actor: foundation.NewActor(sessionID, model.BoardTodo, apply, func(fact Fact) string {
		return fact.IdempotencyKey
	}, func(fact Fact) foundation.Change {
		return foundation.Watermark(fact.SourceSeq, fact.PersistedSeq, fact.CauseSeq, fact.CauseToolCallID)
	})}
	return board
}

func (board *Board) limits(provider func() worktable.Limits) worktable.Limits {
	if provider == nil {
		return worktable.Limits{}
	}
	return provider()
}

// Apply applies one todo fact.
func (board *Board) Apply(ctx context.Context, fact Fact) (model.BoardChanged, bool, error) {
	return board.actor.Apply(ctx, fact)
}

// Snapshot returns the current todo board.
func (board *Board) Snapshot(ctx context.Context) (model.BoardSnapshot, error) {
	return board.actor.Snapshot(ctx)
}

// Close drains the board actor.
func (board *Board) Close() {
	if board != nil {
		board.actor.Close()
	}
}
