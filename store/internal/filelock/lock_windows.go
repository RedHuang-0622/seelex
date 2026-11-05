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
