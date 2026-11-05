// Package filelock provides the repository's one cross-process byte-range lock
// used around small read-modify-write JSON indexes.
package filelock

import (
	"fmt"
	"os"
)

// Handle takes an exclusive lock on byte zero of an already opened lock file.
// The kernel releases the lock when the handle closes, including process death.
func Handle(file *os.File) error { return lockHandle(file) }

// UnlockHandle releases byte zero of an already opened lock file.
func UnlockHandle(file *os.File) error { return unlockHandle(file) }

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
