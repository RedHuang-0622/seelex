package boardset

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/RedHuang-0622/seelex/application/execution/board/subagentboard"
	"github.com/RedHuang-0622/seelex/application/execution/board/taskboard"
	"github.com/RedHuang-0622/seelex/application/execution/board/teamworkboard"
	"github.com/RedHuang-0622/seelex/application/execution/board/todoboard"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/worktable"
)

var ErrUnknownBoard = errors.New("boardset: unknown board kind")
var ErrBoardClosed = errors.New("boardset: registry is closed")

// Registry owns one set of domain board actors per session.
type Registry struct {
	mu     sync.Mutex
	limits func() worktable.Limits
	sets   map[string]*Set
	closed bool
}

type Set struct {
	todo     *todoboard.Board
	task     *taskboard.Board
	subagent *subagentboard.Board
	teamwork *teamworkboard.Board
}

// NewRegistry constructs the board composition root.
func NewRegistry(limits func() worktable.Limits) *Registry {
	return &Registry{limits: limits, sets: make(map[string]*Set)}
}

func (registry *Registry) set(sessionID string) (*Set, error) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if registry.closed {
		return nil, ErrBoardClosed
	}
	if registry.sets == nil {
		registry.sets = make(map[string]*Set)
	}
	if existing := registry.sets[sessionID]; existing != nil {
		return existing, nil
	}
	created := &Set{
		todo:     todoboard.New(sessionID, registry.limits),
		task:     taskboard.New(sessionID, registry.limits),
		subagent: subagentboard.New(sessionID, registry.limits),
		teamwork: teamworkboard.New(sessionID),
	}
	registry.sets[sessionID] = created
	return created, nil
}

// ApplyTasks updates Todo and Task boards. Exact source fingerprints are
// idempotent, so unrelated refresh signals do not emit duplicate changes.
func (registry *Registry) ApplyTasks(
	ctx context.Context,
	sessionID string,
	tasks []dto.TaskRecord,
	asyncRuns []dto.AsyncRunRecord,
	plan *model.PlanState,
	sourceSeq, persistedSeq, causeSeq uint64,
) ([]model.BoardChanged, error) {
	set, err := registry.set(sessionID)
	if err != nil {
		return nil, err
	}
	if tasks == nil {
		tasks = []dto.TaskRecord{}
	}
	changed := make([]model.BoardChanged, 0, 2)
	var failures []error

	todoSignature := signature(taskBoardInput(tasks))
	todoChange, applied, applyErr := set.todo.Apply(ctx, todoboard.Fact{
		Tasks: tasks, IdempotencyKey: "todo:" + todoSignature,
		SourceSeq: sourceSeq, PersistedSeq: persistedSeq, CauseSeq: causeSeq,
	})
	if applyErr != nil {
		failures = append(failures, fmt.Errorf("todoboard: %w", applyErr))
	} else if applied {
		changed = append(changed, todoChange)
	}

	taskSignature := signature(struct {
		Tasks []dto.TaskRecord
		Async []dto.AsyncRunRecord
		Plan  *model.PlanState
	}{taskBoardInput(tasks), asyncRuns, plan})
	taskChange, applied, applyErr := set.task.Apply(ctx, taskboard.Fact{
		Tasks: tasks, AsyncRuns: asyncRuns, Plan: plan,
		IdempotencyKey: "task:" + taskSignature,
		SourceSeq:      sourceSeq, PersistedSeq: persistedSeq, CauseSeq: causeSeq,
	})
	if applyErr != nil {
		failures = append(failures, fmt.Errorf("taskboard: %w", applyErr))
	} else if applied {
		changed = append(changed, taskChange)
	}
	return changed, errors.Join(failures...)
}

// ApplySubagents updates only the subagent board.
func (registry *Registry) ApplySubagents(
	ctx context.Context,
	sessionID string,
	tree []dto.SubAgentTreeNode,
	tasks []dto.TaskRecord,
	sourceSeq, persistedSeq, causeSeq uint64,
) ([]model.BoardChanged, error) {
	set, err := registry.set(sessionID)
	if err != nil {
		return nil, err
	}
	change, applied, err := set.subagent.Apply(ctx, subagentboard.Fact{
		Tree: tree, Tasks: tasks,
		IdempotencyKey: "subagent:" + signature(struct {
			Tree  []dto.SubAgentTreeNode
			Tasks []dto.TaskRecord
		}{tree, tasks}),
		SourceSeq: sourceSeq, PersistedSeq: persistedSeq, CauseSeq: causeSeq,
	})
	if err != nil || !applied {
		return nil, err
	}
	return []model.BoardChanged{change}, nil
}

// ApplyTeamwork updates only the teamwork board.
func (registry *Registry) ApplyTeamwork(
	ctx context.Context,
	sessionID string,
	view *dto.TeamworkBoardView,
	sourceSeq, persistedSeq, causeSeq uint64,
) ([]model.BoardChanged, error) {
	set, err := registry.set(sessionID)
	if err != nil {
		return nil, err
	}
	change, applied, err := set.teamwork.Apply(ctx, teamworkboard.Fact{
		View: view, IdempotencyKey: "teamwork:" + signature(view),
		SourceSeq: sourceSeq, PersistedSeq: persistedSeq, CauseSeq: causeSeq,
	})
	if err != nil || !applied {
		return nil, err
	}
	return []model.BoardChanged{change}, nil
}

// Snapshot returns one board for one session.
func (registry *Registry) Snapshot(ctx context.Context, sessionID string, kind model.BoardKind) (model.BoardSnapshot, error) {
	set, err := registry.set(sessionID)
	if err != nil {
		return model.BoardSnapshot{}, err
	}
	switch kind {
	case model.BoardTodo:
		return set.todo.Snapshot(ctx)
	case model.BoardTask:
		return set.task.Snapshot(ctx)
	case model.BoardSubagent:
		return set.subagent.Snapshot(ctx)
	case model.BoardTeamwork:
		return set.teamwork.Snapshot(ctx)
	default:
		return model.BoardSnapshot{}, ErrUnknownBoard
	}
}

// SnapshotAll returns all four domain boards in the stable display order.
func (registry *Registry) SnapshotAll(ctx context.Context, sessionID string) ([]model.BoardSnapshot, error) {
	out := make([]model.BoardSnapshot, 0, len(model.BoardKinds()))
	for _, kind := range model.BoardKinds() {
		snapshot, err := registry.Snapshot(ctx, sessionID, kind)
		if err != nil {
			return nil, err
		}
		out = append(out, snapshot)
	}
	return out, nil
}

// Close drains every board actor.
func (registry *Registry) Close() {
	if registry == nil {
		return
	}
	registry.mu.Lock()
	if registry.closed {
		registry.mu.Unlock()
		return
	}
	registry.closed = true
	sets := make([]*Set, 0, len(registry.sets))
	for _, set := range registry.sets {
		sets = append(sets, set)
	}
	registry.sets = nil
	registry.mu.Unlock()
	for _, set := range sets {
		set.todo.Close()
		set.task.Close()
		set.subagent.Close()
		set.teamwork.Close()
	}
}

func taskBoardInput(tasks []dto.TaskRecord) []dto.TaskRecord {
	out := append([]dto.TaskRecord(nil), tasks...)
	sort.SliceStable(out, func(left, right int) bool { return out[left].ID < out[right].ID })
	return out
}

func signature(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}
