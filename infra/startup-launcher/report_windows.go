//go:build windows

package main

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func reportStartupError(err error) {
	message := fmt.Sprintf("Seelex 启动失败\n\n%v\n\n请先运行 scripts/build-jobs.sh 重建 guidev。", err)
	// TUI 启动器是控制台子系统：绝不能弹模态 MessageBox 把 CLI/自动化调用永久挂住。
	if startupMode == "tui" {
		fmt.Fprintln(os.Stderr, message)
		return
	}
	text, textErr := windows.UTF16PtrFromString(message)
	caption, captionErr := windows.UTF16PtrFromString("Seelex")
	if textErr != nil || captionErr != nil {
		fmt.Fprintln(os.Stderr, message)
		return
	}
	_, _ = windows.MessageBox(0, text, caption, windows.MB_OK|windows.MB_ICONERROR|windows.MB_SETFOREGROUND)
}
