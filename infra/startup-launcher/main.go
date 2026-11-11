// Command startup-launcher 是 guidev 根目录下 GUI/TUI split 启动项的薄 exe。
//
// 同一份源码由 scripts/build-dev.sh 编译两次：
//
//	-X main.startupMode=gui -> seelex_gui_split.exe
//	-X main.startupMode=tui -> seelex_tui_split.exe
//
// 它只做四件事：定位同目录 bin/ 里的前端产物、把工作目录固定到启动器目录、
// 追加 -topology=split、启动后退出。参数解析与路径判定在 internal/launcher。
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/RedHuang-0622/seelex/internal/launcher"
)

const (
	exitResolve = 3
	exitStart   = 126
)

var startupMode = launcher.StartupGUI

func main() {
	self, err := os.Executable()
	if err != nil {
		reportStartupError(fmt.Errorf("无法确定启动项路径：%w", err))
		os.Exit(exitResolve)
	}
	if resolved, resolveErr := filepath.EvalSymlinks(self); resolveErr == nil {
		self = resolved
	}

	spec, err := launcher.ResolveStartup(self, startupMode, os.Args[1:])
	if err != nil {
		reportStartupError(err)
		os.Exit(exitResolve)
	}
	if err := launcher.Start(spec, os.Stdin, os.Stdout, os.Stderr); err != nil {
		reportStartupError(fmt.Errorf("无法启动 %s：%w", spec.Target, err))
		os.Exit(exitStart)
	}
}
