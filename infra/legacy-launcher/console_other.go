//go:build !windows

package main

import (
	"io"
	"os"
)

// noticeWriter 在非 Windows 上就是 stderr：终端、管道、重定向三者都通用，
// 也不存在"GUI 子系统进程没有控制台"这种形态。
func noticeWriter() (io.Writer, func()) {
	return os.Stderr, func() {}
}
