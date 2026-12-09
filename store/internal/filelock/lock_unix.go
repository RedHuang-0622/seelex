//go:build !windows

package filelock

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func lockHandle(file *os.File) error {
	if file == nil {
		return errors.New("filelock: nil file")
	}
	for {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
		if err == nil {
			return nil
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		return fmt.Errorf("filelock: flock: %w", err)
	}
}

// tryLockHandle 非阻塞尝试；返回 (false, nil) 表示锁在别人手里。
func tryLockHandle(file *os.File) (bool, error) {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, syscall.EWOULDBLOCK), errors.Is(err, syscall.EAGAIN), errors.Is(err, syscall.EINTR):
		return false, nil
	default:
		return false, fmt.Errorf("filelock: flock (non-blocking): %w", err)
	}
}

func unlockHandle(file *os.File) error {
	if file == nil {
		return nil
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_UN); err != nil {
		return fmt.Errorf("filelock: flock unlock: %w", err)
	}
	return nil
}
