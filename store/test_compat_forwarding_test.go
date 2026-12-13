package store

// Test-only forwarding keeps legacy package-local regression cases readable
// without reintroducing production facade methods. New tests should call the
// concrete owner (repository.layout.{boards,teamwork,records}) directly.

import (
	"context"
	"encoding/json"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

type BoardRepository interface {
	WriteGoalBoard(context.Context, Key, dto.GoalBoardMeta) error
	ReadGoalBoard(context.Context, Key) (dto.GoalBoardMeta, error)
	WriteTeamBoard(context.Context, Key, dto.TeamBoardMeta) error
	ReadTeamBoard(context.Context, Key) (dto.TeamBoardMeta, error)
}

func Boards(repository Repository) (BoardRepository, bool) {
	boards, ok := repository.(BoardRepository)
	return boards, ok
}

func (router *Router) BoardsFor() (BoardRepository, bool) {
	if router == nil {
		return nil, false
	}
	var boards BoardRepository
	var ok bool
	_ = router.withRepository(func(repository Repository, _ string) error {
		boards, ok = Boards(repository)
		return nil
	})
	return boards, ok
}

func (repository *jsonRepository) ReadGoalBoard(ctx context.Context, key Key) (dto.GoalBoardMeta, error) {
	return repository.layout.boards.ReadGoalBoard(ctx, key)
}

func (repository *jsonRepository) ReadTeamBoard(ctx context.Context, key Key) (dto.TeamBoardMeta, error) {
	return repository.layout.boards.ReadTeamBoard(ctx, key)
}

func (repository *jsonRepository) ReadToolRecordSnapshot(ctx context.Context, key Key) (json.RawMessage, bool, error) {
	raw, found, err := repository.layout.records.Read(ctx, key)
	return raw, found, err
}

func (repository *jsonRepository) WriteGoalBoard(ctx context.Context, key Key, meta dto.GoalBoardMeta) error {
	return repository.layout.boards.WriteGoalBoard(ctx, key, meta)
}

func (repository *jsonRepository) WriteTeamBoard(ctx context.Context, key Key, meta dto.TeamBoardMeta) error {
	return repository.layout.boards.WriteTeamBoard(ctx, key, meta)
}

func (repository *jsonRepository) AppendToolRecordSnapshot(ctx context.Context, key Key, payload any) error {
	return repository.layout.records.Append(ctx, key, payload)
}
