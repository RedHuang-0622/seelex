//go:build windows

package filelock

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func lockHandle(file *os.File) error {
	if file == nil {
		return errors.New("filelock: nil file")
	}
	overlapped := new(windows.Overlapped)
	if err := windows.LockFileEx(
		windows.Handle(file.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK,
		0, 1, 0, overlapped,
	); err != nil {
		return fmt.Errorf("filelock: lockfileex: %w", err)
	}
	return nil
}

// tryLockHandle 非阻塞尝试；返回 (false, nil) 表示锁在别人手里。
// ERROR_LOCK_VIOLATION 是 LockFileEx 在 LOCKFILE_FAIL_IMMEDIATELY 下的"已被占用"。
func tryLockHandle(file *os.File) (bool, error) {
	overlapped := new(windows.Overlapped)
	err := windows.LockFileEx(
		windows.Handle(file.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, 1, 0, overlapped,
	)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, windows.ERROR_LOCK_VIOLATION), errors.Is(err, windows.ERROR_IO_PENDING):
		return false, nil
	default:
		return false, fmt.Errorf("filelock: lockfileex (non-blocking): %w", err)
	}
}

func unlockHandle(file *os.File) error {
	if file == nil {
		return nil
	}
	overlapped := new(windows.Overlapped)
	if err := windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, overlapped); err != nil {
		return fmt.Errorf("filelock: unlockfileex: %w", err)
	}
	return nil
}
