//go:build windows

package root

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

const (
	fileLockInitialBackoff = 1 * time.Millisecond
	fileLockMaxBackoff     = 25 * time.Millisecond
)

// LockFileExclusive 获取 lockPath 对应的 OS 内核级排他文件锁（Windows 使用 LockFileEx）。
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

	handle := windows.Handle(file.Fd())
	backoff := fileLockInitialBackoff
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()

	for {
		var ol windows.Overlapped
		lockErr := windows.LockFileEx(
			handle,
			windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
			0,
			1,
			0,
			&ol,
		)
		if lockErr == nil {
			var once sync.Once
			return func() error {
				var releaseErr error
				once.Do(func() {
					var unlockOL windows.Overlapped
					uErr := windows.UnlockFileEx(handle, 0, 1, 0, &unlockOL)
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

		if !errors.Is(lockErr, windows.ERROR_LOCK_VIOLATION) && !errors.Is(lockErr, windows.ERROR_IO_PENDING) {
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
