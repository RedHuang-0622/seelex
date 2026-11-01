// seelex-hub 是 Seelex 控制板（supervisor + 会话索引 + 租约）的入口。
//
// 这个文件只做三件事：解析参数、装配（boot/hub.go）、跑起来。任何"如果是 X 就 Y"
// 的业务判定都不许出现在 infra/ 下——那属于 application（见
// docs/arch/infra-binaries-and-entries.md §2 铁律 2）。文件上限 200 行，超了就是
// 业务在往里长，必须打回。
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/RedHuang-0622/seelex/boot"
	"github.com/RedHuang-0622/seelex/internal/buildinfo"
)

// 退出码是脚本可依赖的契约：
//
//	0 = 正常结束；2 = 参数/装配错误；3 = 运行时未接线（P0 骨架期）
const (
	exitUsage    = 2
	exitNotWired = 3
)

func main() {
	fs := flag.NewFlagSet("seelex-hub", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	showVersion := fs.Bool("version", false, "打印 Version 与 ProtoVersion 后退出")
	showHealth := fs.Bool("health", false, "打印本进程自检 JSON 后退出（不依赖外部服务）")
	fs.Usage = usage(fs)

	if err := fs.Parse(os.Args[1:]); err != nil {
		// flag 已经把错误与帮助文案打到 stderr；-h/--help 是"用户要的"，退 0。
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		os.Exit(exitUsage)
	}

	app, err := boot.RunHub(boot.HubOptions{Version: buildinfo.Version, Out: os.Stdout})
	if err != nil {
		fmt.Fprintf(os.Stderr, "seelex-hub: %v\n", err)
		os.Exit(exitUsage)
	}
	defer func() {
		if err := app.Shutdown(); err != nil {
			fmt.Fprintf(os.Stderr, "seelex-hub: shutdown: %v\n", err)
		}
	}()

	switch {
	case *showVersion:
		if err := boot.WriteVersion(os.Stdout, buildinfo.Version); err != nil {
			os.Exit(1)
		}
		return
	case *showHealth:
		if err := app.Health().WriteJSON(os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "seelex-hub: health: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if err := app.Serve(); err != nil {
		fmt.Fprintf(os.Stderr, "seelex-hub: %v\n", err)
		if errors.Is(err, boot.ErrRuntimeNotWired) {
			os.Exit(exitNotWired)
		}
		os.Exit(1)
	}
}

func usage(fs *flag.FlagSet) func() {
	return func() {
		out := os.Stdout
		fmt.Fprint(out, `seelex-hub — Seelex 控制板（单实例常驻：会话索引 / 路由 / 租约 / 观察者扇出）

用法:
  seelex-hub [flags]

自检:
  --version     打印两行：Version（与 seelex_tui/seelex_gui 同源）与协议版本
  --health      打印本进程自检 JSON（不依赖外部服务；P0 为 status=degraded, ready=false）
  --help        打印本帮助后退出

退出码:
  0 正常 / 2 参数或装配错误 / 3 运行时未接线（P0 骨架期）

说明:
  P0 只交付入口骨架；控制板运行时随 P1（wi-p1-index / wi-p1-push / wi-p1-lease）接线。
`)
	}
}
