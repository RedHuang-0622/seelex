//go:build windows

package localhub

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

// instanceLock 是 hub 的单实例锁（Windows）。
//
// 机制：**命名互斥体**（`Local\seelex-hub-<install_id>`）。
// 选它而不是锁文件的理由有三条，都是 Windows 特有的：
//  1. 进程被强杀（任务管理器 / Stop-Process / 蓝屏）时，内核回收句柄即释放锁，
//     不会留下"文件还在、其实没人持锁"的假占用——锁文件做不到这一点，只能靠
//     心跳超时去猜；
//  2. 没有抢占窗口：CreateMutex 的返回值 + ERROR_ALREADY_EXISTS 是原子的，
//     两个 hub 同时启动时只有一个能拿到，不需要"先建文件再判断"的两次系统调用；
//  3. 名字带 `Local\` 前缀：作用域是当前登录会话，不同用户的 hub 不互相打架，
//     也不会在全局命名空间里留下需要管理员权限才能查的僵尸对象。
//
// 判据：拿到 ERROR_ALREADY_EXISTS 就把返回的句柄**立刻关掉**再报错——
// 持着它会让互斥体对象一直活着，后续实例即使前者已退出也会继续撞 ALREADY_EXISTS。
func acquireInstanceLock(stateDir, installID string) (*instanceLock, error) {
	name := `Local\seelex-hub-` + installID
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, fmt.Errorf("boot: 互斥体名字非法 %q: %w", name, err)
	}
	handle, err := windows.CreateMutex(nil, true, namePtr)
	if err != nil {
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			// 这个句柄是"同名对象"的第二个引用，不是所有权；不关就是泄漏。
			_ = windows.CloseHandle(handle)
			return nil, fmt.Errorf("%w（命名互斥体 %s 已被另一个实例持有）", ErrHubAlreadyRunning, name)
		}
		return nil, fmt.Errorf("boot: 创建命名互斥体 %s: %w", name, err)
	}
	return &instanceLock{handle: handle, stateDir: stateDir, name: name}, nil
}

type instanceLock struct {
	handle   windows.Handle
	stateDir string
	name     string
}

// Release 关句柄即释放（幂等：Release 之后句柄置零）。
func (l *instanceLock) Release() error {
	if l == nil || l.handle == 0 {
		return nil
	}
	handle := l.handle
	l.handle = 0
	if err := windows.CloseHandle(handle); err != nil {
		return fmt.Errorf("boot: 释放命名互斥体 %s: %w", l.name, err)
	}
	return nil
}

// Describe 返回给人看的锁机制说明（启动日志与 --health 用）。
func (l *instanceLock) Describe() string {
	if l == nil {
		return "未持有单实例锁"
	}
	return "命名互斥体 " + l.name
}
