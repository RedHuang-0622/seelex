//go:build !windows

package localhub

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// instanceLock 是 hub 的单实例锁（Unix）。
//
// 机制：对 `<stateDir>/hub.lock` 做 `flock(LOCK_EX|LOCK_NB)`。
// flock 的锁跟着文件描述符走：进程被 kill -9 时内核收回 fd 并释放锁，锁文件本身
// 留在磁盘上没关系（存在≠被持有），所以不需要心跳超时去判陈旧——这正是选 flock
// 而不是"写 pid 文件"的理由。Windows 侧对应命名互斥体（见 hub_lock_windows.go：
// 同一件事在两个平台上都有内核级释放语义）。
func acquireInstanceLock(stateDir, installID string) (*instanceLock, error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("boot: 建 stateDir %s: %w", stateDir, err)
	}
	path := filepath.Join(stateDir, "hub.lock")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("boot: 打开锁文件 %s: %w", path, err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%w（flock %s 已被另一个实例持有；install=%s）",
				ErrHubAlreadyRunning, path, installID)
		}
		return nil, fmt.Errorf("boot: flock %s: %w", path, err)
	}
	return &instanceLock{file: file, path: path, stateDir: stateDir}, nil
}

type instanceLock struct {
	file     *os.File
	path     string
	stateDir string
}

// Release 解锁并关文件（幂等）。
func (l *instanceLock) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	file := l.file
	l.file = nil
	unlockErr := syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	closeErr := file.Close()
	if unlockErr != nil {
		return fmt.Errorf("boot: flock 解锁 %s: %w", l.path, unlockErr)
	}
	if closeErr != nil {
		return fmt.Errorf("boot: 关锁文件 %s: %w", l.path, closeErr)
	}
	return nil
}

// Describe 返回给人看的锁机制说明。
func (l *instanceLock) Describe() string {
	if l == nil {
		return "未持有单实例锁"
	}
	return "flock " + l.path
}
