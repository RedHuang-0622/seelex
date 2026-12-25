//go:build !windows

package root

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

const (
	fileLockInitialBackoff = 1 * time.Millisecond
	fileLockMaxBackoff     = 25 * time.Millisecond
)

// LockFileExclusive 获取 lockPath 对应的 OS 内核级排他文件锁（Unix 使用 syscall.Flock）。
// 锁被占用时按指数退避重试，并严格响应 ctx 取消/超时；返回的 unlock 幂等可重复调用。
func LockFileExclusive(ctx context.Context, lockPath string) (unlock func() error, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return nil, fmt.Errorf("store/root: create lock parent dir for %q: %w", lockPath, err)
	}

	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("store/root: open lock file %q: %w", lockPath, err)
	}

	fd := int(file.Fd())
	backoff := fileLockInitialBackoff
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()

	for {
		lockErr := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
		if lockErr == nil {
			var once sync.Once
			return func() error {
				var releaseErr error
				once.Do(func() {
					uErr := syscall.Flock(fd, syscall.LOCK_UN)
					cErr := file.Close()
					if uErr != nil {
						releaseErr = fmt.Errorf("store/root: unlock file %q: %w", lockPath, uErr)
					} else if cErr != nil {
						releaseErr = fmt.Errorf("store/root: close lock file %q: %w", lockPath, cErr)
					}
				})
				return releaseErr
			}, nil
		}

		if !errors.Is(lockErr, syscall.EWOULDBLOCK) && !errors.Is(lockErr, syscall.EAGAIN) && !errors.Is(lockErr, syscall.EINTR) {
			_ = file.Close()
			return nil, fmt.Errorf("store/root: lock file %q: %w", lockPath, lockErr)
		}

		if err := ctx.Err(); err != nil {
			_ = file.Close()
			return nil, err
		}

		if timer == nil {
			timer = time.NewTimer(backoff)
		} else {
			timer.Reset(backoff)
		}
		select {
		case <-ctx.Done():
			_ = file.Close()
			return nil, ctx.Err()
		case <-timer.C:
		}
		if backoff < fileLockMaxBackoff {
			backoff *= 2
			if backoff > fileLockMaxBackoff {
				backoff = fileLockMaxBackoff
			}
		}
	}
}

// WithFileLock 在 OS 排他文件锁保护下执行 fn，并在返回前保证释放锁。
func WithFileLock(ctx context.Context, lockPath string, fn func() error) error {
	unlock, err := LockFileExclusive(ctx, lockPath)
	if err != nil {
		return err
	}
	fnErr := fn()
	unlockErr := unlock()
	if fnErr != nil {
		return fnErr
	}
	return unlockErr
}
