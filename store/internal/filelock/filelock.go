// Package filelock provides the repository's one cross-process byte-range lock
// used around small read-modify-write JSON indexes.
package filelock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
)

// ErrBusy marks "someone else holds the lock and we stopped waiting". Callers
// may retry; it is not a corrupt-data signal.
var ErrBusy = errors.New("filelock: 锁被占用（忙，可重试）")

// DefaultAcquireBudget 是**不传 ctx 的调用方**等待跨进程锁的上限。
//
// 这是"锁必须有限等待"的唯一一处缺省值：AcquireContext 只认 ctx，
// 需要缺省预算的调用方用它包一层 context.WithTimeout，不得自己另写一个数字。
// sessiond 的 host.invoke 预算表里"锁 2s"一行指的就是这里（store 不能反向
// import boot，所以两表的对应关系只写在注释里，判据仍只有这一份）。
const DefaultAcquireBudget = 2 * time.Second

// acquirePollInterval 是拿不到锁时的重试间隔（非阻塞尝试 + 轮询）。
const acquirePollInterval = 5 * time.Millisecond

// Handle takes an exclusive lock on byte zero of an already opened lock file.
// The kernel releases the lock when the handle closes, including process death.
//
// 无 ctx 版本保持旧语义（阻塞直到拿到）。新增调用方应优先用 AcquireContext，
// 避免在慢盘/竞争者持锁时无限期挂住。
func Handle(file *os.File) error { return lockHandle(file) }

// UnlockHandle releases byte zero of an already opened lock file.
func UnlockHandle(file *os.File) error { return unlockHandle(file) }

// AcquireContext 非阻塞地反复尝试同一把锁，直到拿到、ctx 结束或出错。
//
// ctx 必须有上限（调用方用 DefaultAcquireBudget 或更短的预算包一层）；ctx 结束时
// 返回 ErrBusy（含 ctx 原因），表示"忙，可重试"，而不是把调用方无限期挂在锁上。
func AcquireContext(ctx context.Context, file *os.File) error {
	if file == nil {
		return errors.New("filelock: nil file")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	timer := time.NewTimer(acquirePollInterval)
	defer timer.Stop()
	for {
		acquired, err := tryLockHandle(file)
		if err != nil {
			return err
		}
		if acquired {
			return nil
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(acquirePollInterval)
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: 等锁超过预算: %w", ErrBusy, ctx.Err())
		case <-timer.C:
		}
	}
}

// WithPath opens path as a lock file, takes the exclusive byte-range lock,
// runs fn, and releases the lock even when fn fails.
func WithPath(path string, fn func() error) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("filelock: open %s: %w", path, err)
	}
	defer file.Close()
	if err := Handle(file); err != nil {
		return err
	}
	defer func() { _ = UnlockHandle(file) }()
	return fn()
}

// WithPathContext 是 WithPath 的有界等待版本：拿不到锁返回 ErrBusy。
func WithPathContext(ctx context.Context, path string, fn func() error) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("filelock: open %s: %w", path, err)
	}
	defer file.Close()
	if err := AcquireContext(ctx, file); err != nil {
		return err
	}
	defer func() { _ = UnlockHandle(file) }()
	return fn()
}
