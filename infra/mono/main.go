// Seelex mono 产品组合根：全形态通用产物（headless/backend 装配表唯一所在）。
//
// 本文件整体承接根包 main.go（逐字迁移，import 与函数身份不变）：
// 构建脚本接线（SEELEX_MONO_BUILD_PACKAGE）在 M3b 落地；旧值 `.`（根包）是回滚点——
// 回滚 = 构建目标指回根包 main.go（根包在 M3b 之前仍并存可构建）。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/RedHuang-0622/seelex/boot/monoapp"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/boot/supervisorapp"
	"github.com/RedHuang-0622/seelex/internal/buildinfo"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

// launchFlags 是本入口的命令行参数：flag 名、默认值与说明文案的权威定义在
// internal/startup（启动项可复用的关键——第二个入口只需 BindFlags 一次）。包级绑定
// 保持「启动参数在任何装配之前就位」的既有语义。
//
// 版本号与默认前端不在这里：它们是构建期 ldflags 注入点，权威值在 internal/buildinfo。
var launchFlags = startup.BindFlags(flag.CommandLine)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "✖ %v\n", err)
		os.Exit(1)
	}
}

// run 只做入口该做的事情：解析参数 → pprof 构建钩子 → 版本查询 → 装配（bootstrap）→
// 跑前端 → 关机。装配顺序、逆序关机与错误文案都在 wiring/bootstrap，本文件不再持有
// 任何装配知识——第二个入口（不同 build tag / 不同前端形态）可以直接复用 Run。
func run() error {
	flag.Parse()
	// pprof 构建钩子（-tags pprof）：Go 侧采样端口，默认 127.0.0.1:6060，
	// 与 GUI 前端性能钩子（window.__seelexPerf / PerfStats）配合做内存对照。
	startPprofHook()
	if launchFlags.ShowVersion {
		// 与 seelex-hub / seelex-sessiond 走同一个 helper（boot.WriteVersion）：
		// 四产物 --version 都是「Version 一行 + proto vN 一行」，脚本可以直接逐字比对。
		// TUI/GUI 是协议参与方，不报 ProtoVersion 会让现场版本排查只回答一半问题
		// （见 docs/arch/session-split-implementation-spec.md 的 P0 判据）。
		return shared.WriteVersion(os.Stdout, buildinfo.Version)
	}
	if launchFlags.Diagnose {
		// 诊断可读化（wi-m4-product）：只连板子、只读端口，**不装配引擎**。
		// 放在 boot.Run 之前是判据的一部分——装配失败（缺 config、数据根被占）的
		// 机器上，这条入口仍然要给得出"缺什么"的读数。
		return supervisorapp.Diagnose(context.Background(), supervisorapp.DiagnoseOptions{
			Version: buildinfo.Version,
			Out:     os.Stdout,
		})
	}
	// 拓扑形态必须在**装配之前**分流：`-topology=split` 的意义就是"前端进程里
	// 没有引擎"，而 `boot.Run` 会无条件装配 application.Service / runtime / store。
	// 让 split 走 Run 再报错，等于把引擎装起来只为了说一句"我用不着它"。
	//
	// 解释点是 `boot.ResolveTopology`（不是 ParseTopology）：`-topology` 没给时
	// 按前端取缺省——tui 与 gui 的缺省形态都是 split（二者的进程内装配表已随
	// 2026-11-08 mono 前端形态退役删除：前端进程不再自带引擎；裸拉 exe / 双击
	// 不落单体），headless / backend 仍缺省 mono（backend 只有 mono 有装配表）。
	topology, topologyErr := shared.ResolveTopology(launchFlags.Topology, launchFlags.FrontendMode, startup.TopologyExplicit(flag.CommandLine))
	if topologyErr != nil {
		return topologyErr
	}
	launchFlags.Topology = string(topology)
	if topology == shared.TopologySplit {
		return supervisorapp.SplitServe(context.Background(), launchFlags, buildinfo.Version, os.Stderr)
	}
	app, err := monoapp.Run(monoapp.Options{Flags: launchFlags, Version: buildinfo.Version})
	if err != nil {
		return err
	}
	defer app.Shutdown()
	return app.Serve()
}
