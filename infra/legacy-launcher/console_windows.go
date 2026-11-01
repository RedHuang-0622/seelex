//go:build windows

package main

import (
	"io"
	"os"

	"golang.org/x/sys/windows"
)

// AttachConsole 不在 golang.org/x/sys/windows 的封装里（v0.48.0），所以直接取
// kernel32 的导出符号。只为一个调用点引入 syscall 包装，比把整个"没有控制台"
// 的情形做成静默失败要好：GUI 的旧路径从终端被调用时必须看得见提示。
var (
	kernel32DLL            = windows.NewLazySystemDLL("kernel32.dll")
	procAttachConsole      = kernel32DLL.NewProc("AttachConsole")
	attachParentProcessArg = ^uintptr(0) // (DWORD)-1 = ATTACH_PARENT_PROCESS
)

// noticeWriter 决定迁移提示往哪写。三个现场：
//
//  1. TUI 的旧路径（控制台子系统）：stderr 就是终端，直接写；
//  2. GUI 的旧路径（-H windowsgui）被**从终端里**调用：GUI 子系统进程本来没有
//     控制台，先 AttachConsole 到父进程的 console、再打开 CONOUT$ 才看得见；
//  3. GUI 的旧路径双击启动：父进程（Explorer）没有 console，AttachConsole 失败
//     →**保持安静**。给旧 GUI 路径配一个陪着整个会话的控制台窗口才是功能降级。
//
// 判据顺序是"先看现有句柄能不能写"：GetFileType 对终端、文件、管道都返回非
// UNKNOWN（`2>` 重定向到管道时走这条），只有"没有标准句柄"（GUI 双击）才落到
// attach 分支。
func noticeWriter() (io.Writer, func()) {
	handle := windows.Handle(windows.STD_ERROR_HANDLE)
	if kind, err := windows.GetFileType(handle); err == nil && kind != windows.FILE_TYPE_UNKNOWN {
		return os.Stderr, func() {}
	}
	if attached, _, _ := procAttachConsole.Call(attachParentProcessArg); attached == 0 {
		return os.Stderr, func() {}
	}
	console, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0)
	if err != nil {
		return os.Stderr, func() {}
	}
	return console, func() { _ = console.Close() }
}
