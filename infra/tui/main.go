// Seelex TUI 产品入口：只包含 TUI 前端需要的组合根。
//
// 生态位（决议 2026-11-11，docs/2026-11-11-tui-slimming/plan.md）：TUI 产物只关注
// TUI——不承载 hub/sessiond/GUI/headless 的实现；进程编排复用
// boot/supervisorapp（ServeTUI → SplitServe），启动参数复用 internal/startup。
// mono 退役后（2026-11-21），本产物是默认 seelex 产物
// （split 栈：TUI 前端 + hub/sessiond 子进程）。
//
// 构建脚本接线（SEELEX_TUI_BUILD_PACKAGE）在 M3b 落地；旧值 `.`（根包）是回滚点。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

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
// （TUI 产物注入 DefaultFrontend=tui）。
var launchFlags = startup.BindFlags(flag.CommandLine)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "✖ %v\n", err)
		os.Exit(1)
	}
}

// run 只做入口该做的事情：解析参数 → pprof 构建钩子 → 版本/诊断查询 → 日志
// 出口 → ServeTUI。装配顺序与关机在 supervisorapp（split 形态的收尾走级联），
// 本文件只持有日志句柄（defer 关闭），不复制任何装配知识。
func run() error {
	flag.Parse()
	// pprof 构建钩子（-tags pprof）：与 hub/sessiond/gui 共用 internal/pprofhook。
	pprofhook.Start()
	if launchFlags.ShowVersion {
		// 与 seelex-hub / seelex-sessiond 走同一个 helper（boot.WriteVersion）：
		// 四产物 --version 都是「Version 一行 + proto vN 一行」。
		return shared.WriteVersion(os.Stdout, buildinfo.Version)
	}
	if launchFlags.Diagnose {
		// 诊断可读化：只连板子、只读端口，不装配引擎——TUI 产物同样适用。
		// 诊断在 altscreen 之外直写 stdout（读数给人看），不属于日志出口链路。
		return supervisorapp.Diagnose(context.Background(), supervisorapp.DiagnoseOptions{
			Version: buildinfo.Version,
			Out:     os.Stdout,
		})
	}
	if _, err := startup.ParsePermissionProfile(launchFlags.PermissionMode); err != nil {
		fmt.Fprintf(os.Stderr, "✖ 非法 -permission=%s\n", err)
		os.Exit(2)
	}
	// P2 修复：TUI 终端循环跑在 tea.WithAltScreen() 下，日志 Out 直写 stderr 会
	// 与已画帧共用终端缓冲，流式回合期间帧底被滚动日志持续冲掉。TUI 产物链路
	// 的全部日志 Out（驱动帧日志 + hub/sessiond 子进程输出）落数据根下的
	// logs/tui-frontend-<日>.log（见 frontend_log.go）；数据根不可得或打开失败
	// 退 io.Discard——绝不退回 stderr/stdout。句柄由本入口持有，退出时关闭。
	logOut, closeLog := tuiFrontendOut(launchFlags.StorePath, time.Now)
	defer closeLog()
	return supervisorapp.ServeTUI(context.Background(), launchFlags, buildinfo.Version,
		startup.TopologyExplicit(flag.CommandLine), logOut)
}
