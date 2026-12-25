// seelex-memoryd 是 Seelex 独立异步记忆收敛守护进程的薄壳入口。
//
// 本文件只做参数解析、装配（boot/memorydapp）与生命周期驱动（Run → Serve → Shutdown）；
// 所有队列调度、收敛与 RPC 处理逻辑均位于 boot/memorydapp 与 kernel/memory/consolidate。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/RedHuang-0622/seelex/boot/memorydapp"
	"github.com/RedHuang-0622/seelex/internal/buildinfo"
	"github.com/RedHuang-0622/seelex/internal/pprofhook"
)

const exitUsage = 2

func main() {
	fs := flag.NewFlagSet("seelex-memoryd", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	showVersion := fs.Bool("version", false, "打印 Version 与 ProtoVersion 后退出")
	showHealth := fs.Bool("health", false, "打印本进程自检 JSON 后退出（不依赖外部服务）")
	addr := fs.String("addr", memorydapp.DefaultAddr, "监听地址（环回 TCP 如 127.0.0.1:47321，或 unix:///path/to.sock）")
	dataRoot := fs.String("data-root", "", "agent 数据根（.seelex 目录，用于 L2 全局与 Dot 记忆落盘）")

	fs.Usage = memorydapp.Usage(os.Stdout)
	if err := fs.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		os.Exit(exitUsage)
	}

	pprofhook.Start()

	opts := memorydapp.Options{
		Version:  buildinfo.Version,
		Addr:     *addr,
		DataRoot: *dataRoot,
		Out:      os.Stdout,
		ErrOut:   os.Stderr,
	}

	switch {
	case *showVersion:
		if err := memorydapp.WriteVersion(os.Stdout, buildinfo.Version); err != nil {
			os.Exit(1)
		}
		return
	case *showHealth:
		if err := memorydapp.SelfCheck(opts).WriteJSON(os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "seelex-memoryd: health: %v\n", err)
			os.Exit(1)
		}
		return
	}

	app, err := memorydapp.Run(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "seelex-memoryd: %v\n", err)
		os.Exit(exitUsage)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := app.Shutdown(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "seelex-memoryd: shutdown: %v\n", err)
		}
	}()

	if err := app.Serve(); err != nil {
		fmt.Fprintf(os.Stderr, "seelex-memoryd: %v\n", err)
		os.Exit(1)
	}
}
