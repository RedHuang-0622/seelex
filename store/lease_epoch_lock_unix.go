//go:build !windows

package store

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// lease_epoch_lock_unix.go — epoch 行临界区的**跨进程**互斥（unix 实现）。
//
// 与 Windows 侧同构：`flock(LOCK_EX)` 由内核按打开的文件描述记账，
// 进程崩溃/被 kill 时内核随 fd 关闭自动放锁，所以同样不需要"锁文件存在即持有"
// 那种必须判活（PID）才会不出错的方案 —— D10 禁止 PID 判活。
//
// 用 flock 而不是 POSIX `fcntl` 记录锁：fcntl 锁按进程记账且"关闭任一 fd 即释放
// 该进程在该文件上的全部锁"，在 defer Close + 多层锁的代码里极易提前放锁。
// flock 的语义是"每个打开的文件描述一份锁"，与这里的临界区形状一致。
//
// 只覆盖 linux/darwin/*bsd 这类提供了 syscall.Flock 的平台；本仓库的构建目标
// 就是这些平台加 Windows（GUI 另算），不支持的平台在此处编译失败而不是静默退化成
// 单进程语义 —— epoch 双写在多进程下没有安全退化档。
func lockLeaseEpochFile(file *os.File) error {
	if file == nil {
		return errors.New("session storage: lease epoch lock: nil file")
	}
	for {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
		if err == nil {
			return nil
		}
		if errors.Is(err, syscall.EINTR) {
			continue // 被信号打断不是失败：重试直到拿到锁
		}
		return fmt.Errorf("flock: %w", err)
	}
}

// unlockLeaseEpochFile 释放 flock；文件本身由调用方 Close。
func unlockLeaseEpochFile(file *os.File) error {
	if file == nil {
		return nil
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_UN); err != nil {
		return fmt.Errorf("flock unlock: %w", err)
	}
	return nil
}
