package teamworkboard

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/RedHuang-0622/seelex/application/execution/board/foundation"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
)

// Fact replaces the teamwork board projection.
type Fact struct {
	View            *dto.TeamworkBoardView
	IdempotencyKey  string
	SourceSeq       uint64
	PersistedSeq    uint64
	CauseSeq        uint64
	CauseToolCallID string
}

// Board owns the independent teamwork projection.
type Board struct {
	actor *foundation.Actor[Fact]
}

// New constructs a teamwork board.
func New(sessionID string) *Board {
	var payload []byte
	apply := func(_ *foundation.State, fact Fact) (foundation.Change, error) {
		if fact.View == nil {
			payload = nil
		} else {
			encoded, err := json.Marshal(fact.View)
			if err != nil {
				return foundation.Change{}, fmt.Errorf("teamworkboard: encode view: %w", err)
			}
			payload = encoded
		}
		return foundation.Change{
			Mutation: model.BoardMutationReset, Payload: payload,
			ActiveSeq: fact.SourceSeq, PersistedSeq: fact.PersistedSeq,
			CauseSeq: fact.CauseSeq, CauseToolCallID: fact.CauseToolCallID,
		}, nil
	}
	return &Board{actor: foundation.NewActor(sessionID, model.BoardTeamwork, apply, func(fact Fact) string {
		return fact.IdempotencyKey
	}, func(fact Fact) foundation.Change {
		return foundation.Watermark(fact.SourceSeq, fact.PersistedSeq, fact.CauseSeq, fact.CauseToolCallID)
	})}
}

// Apply replaces the teamwork view.
func (board *Board) Apply(ctx context.Context, fact Fact) (model.BoardChanged, bool, error) {
	return board.actor.Apply(ctx, fact)
}

// Snapshot returns the teamwork board.
func (board *Board) Snapshot(ctx context.Context) (model.BoardSnapshot, error) {
	return board.actor.Snapshot(ctx)
}

// Close drains the board actor.
func (board *Board) Close() {
	if board != nil {
		board.actor.Close()
	}
}
