package foundation

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/protocol"
	internalactor "github.com/RedHuang-0622/seelex/internal/actor"
)

// ErrBoardClosed is returned after the board actor starts shutting down.
var ErrBoardClosed = errors.New("board: actor closed")

// ErrBoardBusy 表示看板邮箱在预算内投不进去（actor 卡在慢命令或关闭排空）。
// 调用方按"忙，可重试"降级，不得无限期挂在邮箱上。
var ErrBoardBusy = errors.New("board: actor busy（忙，可重试）")

// defaultActorSendBudget 是**读面**（Snapshot）在调用方 ctx 没有截止时间时
// 等待邮箱入队容量的上限。写面（Apply）刻意不受它约束：写路径靠背压保序，
// 不允许凭空产生"忙"失败（见 Apply 注释）。
//
// 与 filelock.DefaultAcquireBudget 同为 2s，但两者是不同资源的等待（邮箱 vs
// 跨进程字节锁），不合并；判据各自只有一处。
const defaultActorSendBudget = 2 * time.Second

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
//
// 入队语义保持**写路径背压**：ctx 没有截止时间时阻塞等邮箱（旧语义），
// 有截止时间时按它收口。理由：Apply 的调用点是 lifecycle 事实消费，
// 投递失败会被 publishBoardResult 当生命周期故障处理（fault guard 直接
// panic 退出进程），所以写路径不允许因为缺省预算产生新的"忙"失败。
func (actor *Actor[T]) Apply(ctx context.Context, fact T) (model.BoardChanged, bool, error) {
	cmd, ok, err := actor.prepare(ctx, command[T]{fact: &fact, apply: true}, 0)
	if err != nil {
		return model.BoardChanged{}, false, err
	}
	if !ok {
		return model.BoardChanged{}, false, ErrBoardClosed
	}
	result, err := waitResult(ctx, cmd)
	return result.changed, result.applied, err
}

// Snapshot reads the current immutable board snapshot.
//
// 入队有界（defaultActorSendBudget；ctx 截止更早则用 ctx）：快照是 GUI 读面，
// 不能因为 board actor 卡在慢命令上无限期等待。
func (actor *Actor[T]) Snapshot(ctx context.Context) (model.BoardSnapshot, error) {
	cmd, ok, err := actor.prepare(ctx, command[T]{}, defaultActorSendBudget)
	if err != nil {
		return model.BoardSnapshot{}, err
	}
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

func (actor *Actor[T]) prepare(ctx context.Context, cmd command[T], waitBudget time.Duration) (command[T], bool, error) {
	cmd.reply = make(chan result, 1)
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return command[T]{}, false, err
		}
	}
	actor.mu.Lock()
	defer actor.mu.Unlock()
	if actor.closed {
		return command[T]{}, false, nil
	}
	// 旧实现 Send 是无限阻塞：邮箱满（actor 卡在一条慢命令/关闭排空）时，
	// 快照读面会把整个收件循环挂住。这里按调用类型分档：
	//   - Snapshot：缺省 2s 预算（ctx 更早则用 ctx），投不进去 → 忙，可重试；
	//   - Apply：0 = 保持阻塞背压（写路径不允许凭空产生"忙"失败），
	//     但调用方给了 ctx 截止时按 ctx 收口。
	budget := waitBudget
	if ctx != nil {
		if deadline, ok := ctx.Deadline(); ok {
			remaining := time.Until(deadline)
			if remaining <= 0 {
				return command[T]{}, false, fmt.Errorf("%w: %w", ErrBoardBusy, context.DeadlineExceeded)
			}
			if budget <= 0 || remaining < budget {
				budget = remaining
			}
		}
	}
	if budget > 0 {
		if !actor.actor.SendTimeout(cmd, budget) {
			return command[T]{}, false, fmt.Errorf("%w: 看板邮箱已满或 actor 正在关闭", ErrBoardBusy)
		}
		return cmd, true, nil
	}
	if !actor.actor.Send(cmd) {
		// actor 在 closed 检查之后被关闭（Send 对关闭返回 false）。
		return command[T]{}, false, nil
	}
	return cmd, true, nil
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
