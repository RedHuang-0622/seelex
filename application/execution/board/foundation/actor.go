package foundation

import (
	"context"
	"errors"
	"sync"

	"github.com/RedHuang-0622/seelex/contract/protocol"
	internalactor "github.com/RedHuang-0622/seelex/internal/actor"
)

// ErrBoardClosed is returned after the board actor starts shutting down.
var ErrBoardClosed = errors.New("board: actor closed")

// ApplyFunc projects one domain fact into a board mutation.
type ApplyFunc[T any] func(*State, T) (Change, error)

type command[T any] struct {
	fact  *T
	apply bool
	reply chan result
}

type result struct {
	changed  model.BoardChanged
	applied  bool
	err      error
	snapshot model.BoardSnapshot
}

// Actor serializes one board's projection state.
type Actor[T any] struct {
	mu     sync.Mutex
	closed bool
	actor  *internalactor.Actor[command[T]]
	state  State
	apply  ApplyFunc[T]
	keyOf  func(T) string
	// watermarkOf lets a duplicate domain fact still advance durable ordering
	// without replaying its rows.
	watermarkOf func(T) Change
	seen        map[string]struct{}
}

// NewActor constructs a board actor. keyOf may return an empty key when the
// fact has no idempotency identity.
func NewActor[T any](
	sessionID string,
	board model.BoardKind,
	apply ApplyFunc[T],
	keyOf func(T) string,
	watermarkOf ...func(T) Change,
) *Actor[T] {
	boardActor := &Actor[T]{
		state: State{SessionID: sessionID, Board: board},
		apply: apply,
		keyOf: keyOf,
		seen:  make(map[string]struct{}),
	}
	if len(watermarkOf) > 0 {
		boardActor.watermarkOf = watermarkOf[0]
	}
	boardActor.actor = internalactor.New(boardActor.handle, internalactor.WithCap(256))
	return boardActor
}

// Apply submits one fact and waits for its projected mutation.
func (actor *Actor[T]) Apply(ctx context.Context, fact T) (model.BoardChanged, bool, error) {
	cmd, ok := actor.prepare(command[T]{fact: &fact, apply: true})
	if !ok {
		return model.BoardChanged{}, false, ErrBoardClosed
	}
	result, err := waitResult(ctx, cmd)
	return result.changed, result.applied, err
}

// Snapshot reads the current immutable board snapshot.
func (actor *Actor[T]) Snapshot(ctx context.Context) (model.BoardSnapshot, error) {
	cmd, ok := actor.prepare(command[T]{})
	if !ok {
		return model.BoardSnapshot{}, ErrBoardClosed
	}
	result, err := waitResult(ctx, cmd)
	return result.snapshot, err
}

// Close drains every command accepted before the close barrier, then stops the
// actor goroutine. It is idempotent.
func (actor *Actor[T]) Close() {
	if actor == nil {
		return
	}
	actor.mu.Lock()
	if actor.closed {
		actor.mu.Unlock()
		return
	}
	actor.closed = true
	barrier := command[T]{reply: make(chan result, 1)}
	actor.actor.Send(barrier)
	actor.mu.Unlock()
	<-barrier.reply
	actor.actor.Close()
	actor.actor.Wait()
}

func (actor *Actor[T]) prepare(cmd command[T]) (command[T], bool) {
	cmd.reply = make(chan result, 1)
	actor.mu.Lock()
	defer actor.mu.Unlock()
	if actor.closed || !actor.actor.Send(cmd) {
		return command[T]{}, false
	}
	return cmd, true
}

func (actor *Actor[T]) handle(cmd command[T]) {
	if !cmd.apply {
		cmd.reply <- result{snapshot: actor.state.Snapshot()}
		return
	}
	if cmd.fact == nil {
		cmd.reply <- result{err: errors.New("board: apply fact is nil")}
		return
	}
	key := ""
	if actor.keyOf != nil {
		key = actor.keyOf(*cmd.fact)
	}
	if key != "" {
		if _, exists := actor.seen[key]; exists {
			if actor.watermarkOf != nil {
				change := actor.watermarkOf(*cmd.fact)
				if change.ActiveSeq > actor.state.ActiveSeq ||
					change.PersistedSeq > actor.state.PersistedSeq {
					change.Mutation = model.BoardMutationUpsert
					change.Rows = nil
					change.Payload = nil
					cmd.reply <- result{changed: actor.state.Apply(change), applied: true}
					return
				}
			}
			cmd.reply <- result{}
			return
		}
	}
	change, err := actor.apply(&actor.state, *cmd.fact)
	if err != nil {
		cmd.reply <- result{err: err}
		return
	}
	if key != "" {
		actor.seen[key] = struct{}{}
	}
	cmd.reply <- result{changed: actor.state.Apply(change), applied: true}
}

func waitResult[T any](ctx context.Context, cmd command[T]) (result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-ctx.Done():
		return result{}, ctx.Err()
	case result := <-cmd.reply:
		return result, result.err
	}
}
