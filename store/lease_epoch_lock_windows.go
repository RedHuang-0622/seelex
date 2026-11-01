//go:build windows

package store

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// lease_epoch_lock_windows.go — epoch 行临界区的**跨进程**互斥（Windows 实现）。
//
// 为什么用 `LockFileEx` 而不是"锁文件存在即持有"：后者的持有时长没有上限，
// 持锁进程被 kill 后就永久卡死，只能靠判活（PID）来救 —— 而 PID 会被复用
// （D10 明确禁止拿 PID 判活）。字节范围锁由内核记账、**随句柄关闭自动释放**
// （进程崩掉/被 TerminateProcess 时由内核收尾），因此不需要任何陈旧锁清理，
// 也不需要记录持锁者身份。
//
// 锁的粒度是每个会话一把锁文件、锁第 0 字节（`bytesLow=1, bytesHigh=0`）：
// 不同会话互不阻塞，同会话的读-改-写严格串行。
//
// Windows 的字节范围锁按"文件对象"记账，同进程内两个句柄的行为不应当被依赖，
// 所以调用方（`withSessionLock`）先取进程内 mutex；这里只负责跨进程那一半。
// 两层加起来才等于"同会话的 epoch 分配全局串行"。
func lockLeaseEpochFile(file *os.File) error {
	if file == nil {
		return errors.New("session storage: lease epoch lock: nil file")
	}
	overlapped := new(windows.Overlapped)
	// 不带 LOCKFILE_FAIL_IMMEDIATELY 即阻塞等待，拿到锁才返回。
	err := windows.LockFileEx(
		windows.Handle(file.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK,
		0, 1, 0, overlapped,
	)
	if err != nil {
		return fmt.Errorf("lockfileex: %w", err)
	}
	return nil
}

// unlockLeaseEpochFile 释放同一个字节范围；锁文件随后由调用方 Close。
func unlockLeaseEpochFile(file *os.File) error {
	if file == nil {
		return nil
	}
	overlapped := new(windows.Overlapped)
	if err := windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, overlapped); err != nil {
		return fmt.Errorf("unlockfileex: %w", err)
	}
	return nil
}
