package taskboard

import (
	"context"

	"github.com/RedHuang-0622/seelex/application/execution/board/foundation"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/worktable"
)

// Fact replaces the task/plan/async projection from runtime sources.
type Fact struct {
	Tasks           []dto.TaskRecord
	AsyncRuns       []dto.AsyncRunRecord
	Plan            *model.PlanState
	IdempotencyKey  string
	SourceSeq       uint64
	PersistedSeq    uint64
	CauseSeq        uint64
	CauseToolCallID string
}

// Board owns task, plan and async work rows.
type Board struct {
	actor  *foundation.Actor[Fact]
	limits func() worktable.Limits
}

// New constructs a task board.
func New(sessionID string, limits func() worktable.Limits) *Board {
	board := &Board{limits: limits}
	apply := func(_ *foundation.State, fact Fact) (foundation.Change, error) {
		rows := board.rows(fact)
		return foundation.Change{
			Mutation: model.BoardMutationReset, Rows: rows,
			ActiveSeq: fact.SourceSeq, PersistedSeq: fact.PersistedSeq,
			CauseSeq: fact.CauseSeq, CauseToolCallID: fact.CauseToolCallID,
		}, nil
	}
	board.actor = foundation.NewActor(sessionID, model.BoardTask, apply, func(fact Fact) string {
		return fact.IdempotencyKey
	}, func(fact Fact) foundation.Change {
		return foundation.Watermark(fact.SourceSeq, fact.PersistedSeq, fact.CauseSeq, fact.CauseToolCallID)
	})
	return board
}

func (board *Board) rows(fact Fact) []model.WorkItem {
	limits := worktable.Limits{}
	if board.limits != nil {
		limits = board.limits()
	}
	rows := make([]model.WorkItem, 0, len(fact.Tasks)+len(fact.AsyncRuns))
	for _, record := range fact.Tasks {
		if record.Kind == "todo" || record.Kind == "subagent" {
			continue
		}
		item := worktable.TaskRecordToWorkItem(record, limits)
		if record.Kind == "plan" && fact.Plan != nil {
			if node, ok := findPlanNode(fact.Plan.Nodes, worktable.PlanNodeIDFor(record)); ok {
				item.Trace = worktable.BoundWorkTrace(append(item.Trace,
					worktable.PlanNodeTrace(node, fact.Plan.Status != model.PlanRunning, limits)...), limits)
				item.Dependencies = worktable.MergeWorkDependencies(item.Dependencies,
					worktable.PlanDependencies(fact.Plan, node.ID))
			}
		}
		rows = append(rows, item)
	}
	rows = append(rows, worktable.AsyncWorkItems(fact.AsyncRuns, limits)...)
	return rows
}

func findPlanNode(nodes []model.PlanNode, id string) (model.PlanNode, bool) {
	for _, node := range nodes {
		if node.ID == id {
			return node, true
		}
		if found, ok := findPlanNode(node.Children, id); ok {
			return found, true
		}
	}
	return model.PlanNode{}, false
}

// Apply replaces task-domain sources.
func (board *Board) Apply(ctx context.Context, fact Fact) (model.BoardChanged, bool, error) {
	return board.actor.Apply(ctx, fact)
}

// Snapshot returns the task board.
func (board *Board) Snapshot(ctx context.Context) (model.BoardSnapshot, error) {
	return board.actor.Snapshot(ctx)
}

// Close drains the board actor.
func (board *Board) Close() {
	if board != nil {
		board.actor.Close()
	}
}
