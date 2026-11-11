// Seelex GUI 产品入口：只包含 GUI 前端需要的组合根。
//
// 生态位（决议 2026-11-10，docs/2026-11-10-gui-slimming/plan.md）：GUI 产物只关注
// GUI——不承载 mono/hub/sessiond/TUI/headless 的实现；进程编排复用
// boot/supervisorapp（ServeGUI → SplitServe），启动参数复用 internal/startup。
// 通用 `seelex` 入口（仓库根）继续服务全部前端形态。
//
// 构建脚本经 SEELEX_GUI_BUILD_PACKAGE 指向本包（旧值 `.` 是回滚点）。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/boot/supervisorapp"
	"github.com/RedHuang-0622/seelex/internal/buildinfo"
	"github.com/RedHuang-0622/seelex/internal/pprofhook"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

// launchFlags 是本入口的命令行参数：flag 名、默认值与说明文案的权威定义在
// internal/startup（启动项可复用的关键——第二个入口只需 BindFlags 一次）。包级绑定
// 保持「启动参数在任何装配之前就位」的既有语义。
//
// 版本号与默认前端不在这里：它们是构建期 ldflags 注入点，权威值在 internal/buildinfo
// （GUI 产物注入 DefaultFrontend=gui）。
var launchFlags = startup.BindFlags(flag.CommandLine)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "✖ %v\n", err)
		os.Exit(1)
	}
}

// run 只做入口该做的事情：解析参数 → pprof 构建钩子 → 版本/诊断查询 → ServeGUI。
// 装配顺序与关机在 supervisorapp（split 形态的收尾走级联），本文件不持有任何装配知识。
func run() error {
	flag.Parse()
	// pprof 构建钩子（-tags pprof）：与 hub/sessiond/tui 共用 internal/pprofhook。
	pprofhook.Start()
	if launchFlags.ShowVersion {
		// 与 seelex-hub / seelex-sessiond 走同一个 helper（boot.WriteVersion）：
		// 四产物 --version 都是「Version 一行 + proto vN 一行」。
		return shared.WriteVersion(os.Stdout, buildinfo.Version)
	}
	if launchFlags.Diagnose {
		// 诊断可读化：只连板子、只读端口，不装配引擎——GUI 产物同样适用。
		return supervisorapp.Diagnose(context.Background(), supervisorapp.DiagnoseOptions{
			Version: buildinfo.Version,
			Out:     os.Stdout,
		})
	}
	return supervisorapp.ServeGUI(context.Background(), launchFlags, buildinfo.Version,
		startup.TopologyExplicit(flag.CommandLine), os.Stderr)
}
