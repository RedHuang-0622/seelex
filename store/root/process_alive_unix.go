//go:build !windows

package root

import (
	"errors"
	"os"
	"syscall"
)

// ProcessAlive 用 signal 0 探测 pid。EPERM 说明进程存在但不属于当前用户，
// 同样按存活处理（否则会把别人的活跃会话数据根误判为陈旧锁）。
//
// 实现唯一（AGENTS §8）：原 internal/proclive，2026-11-18 按判据归属下沉到本包
// （判活只为锁陈旧判定服务，I6 要求底座闭包不得带 internal/*；调用方
// internal/localhub 与 boot/supervisorapp 走本包导出面）。
func ProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	defer process.Release()
	err = process.Signal(syscall.Signal(0))
	return err == nil || errors.Is(err, syscall.EPERM)
}
