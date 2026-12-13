//go:build !tui && !im

// Seelex Web GUI 开发入口：纯 Go HTTP + SSE 宿主，零 Wails/CGO 依赖。
//
// 生态位：与 `infra/gui` 共用 `boot/supervisorapp` 编排与 `gui.NewBridge`，
// 使前端改动无需重新编译 exe 或重启 `hub`/`sessiond`。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/boot/supervisorapp"
	"github.com/RedHuang-0622/seelex/internal/buildinfo"
	"github.com/RedHuang-0622/seelex/internal/pprofhook"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

var (
	launchFlags    = startup.BindFlags(flag.CommandLine)
	webAddr        = flag.String("addr", "127.0.0.1:17777", "Web GUI 监听地址（仅限 loopback，如 127.0.0.1:17777 或 127.0.0.1:0）")
	frontendDir    = flag.String("frontend-dir", "", "前端静态资源磁盘目录（为空回落内嵌资源；非空直读并禁用缓存）")
	watchAssets    = flag.Bool("watch", false, "轮询 --frontend-dir 下 .js/.css/.html 变更并触发浏览器热重载")
	stateDir       = flag.String("state-dir", "", "hub 状态目录（为空使用默认状态目录或 SEELEX_HUB_STATE_DIR）")
	pipePath       = flag.String("pipe", "", "hub 命名管道/socket 路径覆盖（可选）")
	hubBinary      = flag.String("hub-binary", "", "seelex-hub 可执行文件路径覆盖（可选）")
	sessiondBinary = flag.String("sessiond-binary", "", "seelex-sessiond 可执行文件路径覆盖（可选）")
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "✖ %v\n", err)
		os.Exit(1)
	}
}

// run 执行五步入口：解析参数 → pprof 钩子 → 版本/诊断查询 → ServeGUIWeb。
func run() error {
	flag.Parse()
	pprofhook.Start()
	if launchFlags.ShowVersion {
		return shared.WriteVersion(os.Stdout, buildinfo.Version)
	}
	if launchFlags.Diagnose {
		return supervisorapp.Diagnose(context.Background(), supervisorapp.DiagnoseOptions{
			StateDir: *stateDir,
			Version:  buildinfo.Version,
			Out:      os.Stdout,
		})
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return supervisorapp.ServeGUIWeb(ctx, launchFlags, buildinfo.Version, supervisorapp.GUIWebOptions{
		Addr:           *webAddr,
		FrontendDir:    *frontendDir,
		Watch:          *watchAssets,
		StateDir:       *stateDir,
		PipePath:       *pipePath,
		HubBinary:      *hubBinary,
		SessiondBinary: *sessiondBinary,
		Ready: func(accessURL string) {
			fmt.Fprintf(os.Stdout, "Seelex Web GUI: %s\n", accessURL)
		},
	}, os.Stderr)
}
