package subagentboard

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/RedHuang-0622/seelex/application/execution/board/foundation"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/worktable"
)

// Fact replaces subagent tree and task rows.
type Fact struct {
	Tree            []dto.SubAgentTreeNode
	Tasks           []dto.TaskRecord
	IdempotencyKey  string
	SourceSeq       uint64
	PersistedSeq    uint64
	CauseSeq        uint64
	CauseToolCallID string
}

// Board owns subagent rows and the tree payload.
type Board struct {
	actor  *foundation.Actor[Fact]
	limits func() worktable.Limits
}

// New constructs a subagent board.
func New(sessionID string, limits func() worktable.Limits) *Board {
	board := &Board{limits: limits}
	apply := func(_ *foundation.State, fact Fact) (foundation.Change, error) {
		limits := worktable.Limits{}
		if board.limits != nil {
			limits = board.limits()
		}
		rows := make([]model.WorkItem, 0)
		for _, record := range fact.Tasks {
			if record.Kind != "subagent" {
				continue
			}
			rows = append(rows, worktable.TaskRecordToWorkItem(record, limits))
		}
		tree := fact.Tree
		if tree == nil {
			tree = []dto.SubAgentTreeNode{}
		}
		payload, err := json.Marshal(tree)
		if err != nil {
			return foundation.Change{}, fmt.Errorf("subagentboard: encode tree: %w", err)
		}
		return foundation.Change{
			Mutation: model.BoardMutationReset, Rows: rows, Payload: payload,
			ActiveSeq: fact.SourceSeq, PersistedSeq: fact.PersistedSeq,
			CauseSeq: fact.CauseSeq, CauseToolCallID: fact.CauseToolCallID,
		}, nil
	}
	board.actor = foundation.NewActor(sessionID, model.BoardSubagent, apply, func(fact Fact) string {
		return fact.IdempotencyKey
	}, func(fact Fact) foundation.Change {
		return foundation.Watermark(fact.SourceSeq, fact.PersistedSeq, fact.CauseSeq, fact.CauseToolCallID)
	})
	return board
}

// Apply replaces subagent sources.
func (board *Board) Apply(ctx context.Context, fact Fact) (model.BoardChanged, bool, error) {
	return board.actor.Apply(ctx, fact)
}

// Snapshot returns the subagent board.
func (board *Board) Snapshot(ctx context.Context) (model.BoardSnapshot, error) {
	return board.actor.Snapshot(ctx)
}

// Close drains the board actor.
func (board *Board) Close() {
	if board != nil {
		board.actor.Close()
	}
}
