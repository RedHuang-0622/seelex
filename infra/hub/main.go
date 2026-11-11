// seelex-hub —— Seelex 控制板（supervisor + 会话索引 + 租约）的入口。
//
// 这个文件只做三件事：解析参数、装配（boot/hubapp）、跑起来。任何「如果 X 则 Y」
// 的业务判定都不许出现在 infra/ 下——那属于 application（见
// docs/arch/infra-binaries-and-entries.md §2 铁律 2）。文件上限 200 行，超了就是
// 业务在往里长，必须打回。
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/RedHuang-0622/seelex/boot/hubapp"
	"github.com/RedHuang-0622/seelex/internal/buildinfo"
	"github.com/RedHuang-0622/seelex/internal/pprofhook"
)

// 退出码是脚本可依赖的契约：
//
//	0 = 正常结束
//	2 = 参数/装配错误
//	3 = 运行时未接线（P0 骨架期留下的判据，sessiond 仍在用）
//	4 = 本机已有另一个 hub（单实例锁被占用；**不改动** endpoint）
const (
	exitUsage     = 2
	exitNotWired  = 3
	exitContended = 4
)

func main() {
	// 子命令必须在**主 flag 解析之前**分流（P6 wi-p6-headless）：否则 `debug` / `rpc`
	// 会被当成位置参数吃掉，进程直接进常驻服务循环——实测挂住 30 分钟被超时杀掉。
	if len(os.Args) >= 2 && os.Args[1] == "debug" {
		os.Exit(runDebug(os.Args[2:], os.Stdout, os.Stderr))
	}

	// pprof 构建钩子（-tags pprof）：Go 侧采样端口，与 sessiond/tui/gui 共用
	// internal/pprofhook；debug rpc 子命令短命进程不监听（分流在前）。
	pprofhook.Start()

	fs := flag.NewFlagSet("seelex-hub", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	showVersion := fs.Bool("version", false, "打印 Version 与 ProtoVersion 后退出")
	showHealth := fs.Bool("health", false, "打印本进程自检 JSON 后退出（不抢锁、不写 endpoint）")
	stateDir := fs.String("state-dir", "", "hub 状态目录（endpoint 与锁文件）；缺省见 hubapp.DefaultHubStateDir")
	pipePath := fs.String("pipe-path", "", "覆盖默认管道路径（测试/多安装联调用）")
	storePath := fs.String("store-path", "", "数据根里的会话目录（与主程序 -store 同口径）；给定后 hub 才仲裁写权租约")
	debugEndpoint := fs.String("debug-endpoint", "", "debug 监听地址（只环回，如 127.0.0.1:0）；缺省不开 debug 面")
	exitWhenDrained := fs.Bool("exit-when-drained", false, "一次 board.shutdown 收尾完成（在册宿主清零）后本进程自退（P2 级联的最后一步）")
	trayMode := fs.Bool("tray", false, "由 hub 持有系统托盘：打开 GUI、管理 sessiond、关闭前端或完全退出")
	guiBinary := fs.String("gui-binary", "", "托盘打开 GUI 的 exe；空则 SEELEX_GUI_BIN 或 hub 同目录")
	pluginsDir := fs.String("plugins-dir", "", "托盘启动 GUI 时传给 -plugins 的插件根；空则沿用环境变量")
	fs.Usage = usage(fs)

	if err := fs.Parse(os.Args[1:]); err != nil {
		// flag 已经把错误与帮助文案打到 stderr；-h/--help 是用户要的，退 0。
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		os.Exit(exitUsage)
	}

	opts := hubapp.HubOptions{
		Version:         buildinfo.Version,
		Out:             os.Stdout,
		StateDir:        *stateDir,
		PipePath:        *pipePath,
		StorePath:       *storePath,
		DebugEndpoint:   *debugEndpoint,
		ExitWhenDrained: *exitWhenDrained,
		Tray:            *trayMode,
		GUIBinary:       *guiBinary,
		PluginsDir:      *pluginsDir,
	}

	switch {
	case *showVersion:
		if err := hubapp.WriteVersion(os.Stdout, buildinfo.Version); err != nil {
			os.Exit(1)
		}
		return
	case *showHealth:
		health, err := hubapp.HubSelfCheck(opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "seelex-hub: health: %v\n", err)
			os.Exit(exitUsage)
		}
		if err := health.WriteJSON(os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "seelex-hub: health: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// 宿主启动器：`turn.on` 打进没有宿主的会话时，板子要能自己拉起 seelex-sessiond。
	// 这一行曾经缺席——`boot.HubHostLauncher` 有实现、有注释，却没有任何调用点，于是
	// 发布出来的 seelex-hub 对"还没人承载的会话"的 turn.on 一律回 HOST_UNREACHABLE
	// （W7 首次运行代跑实测：装完就能用的那条路断在这里）。
	// 取不到 sessiond（同目录没有、也没有 SEELEX_SESSIOND_BIN）时它返回 nil 并打一行
	// 说明，板子退回"只能接手有人工宿主的会话"，与未装配时行为一致。
	// 位置必须在 --version / --health 之后：那两条是纯打印，多一行就不是约定的两行。
	opts.Launcher = hubapp.HubHostLauncher(opts)

	app, err := hubapp.RunHub(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "seelex-hub: %v\n", err)
		switch {
		case errors.Is(err, hubapp.ErrHubAlreadyRunning):
			os.Exit(exitContended)
		case errors.Is(err, hubapp.ErrRuntimeNotWired):
			os.Exit(exitNotWired)
		}
		os.Exit(exitUsage)
	}
	defer func() {
		if err := app.Shutdown(); err != nil {
			fmt.Fprintf(os.Stderr, "seelex-hub: shutdown: %v\n", err)
		}
	}()

	tray := hubapp.NewHubTray(app)
	tray.Start()
	defer tray.Stop()

	if err := app.Serve(); err != nil {
		fmt.Fprintf(os.Stderr, "seelex-hub: %v\n", err)
		if errors.Is(err, hubapp.ErrRuntimeNotWired) {
			os.Exit(exitNotWired)
		}
		os.Exit(1)
	}
}

func usage(fs *flag.FlagSet) func() {
	return func() {
		out := os.Stdout
		fmt.Fprint(out, `seelex-hub —— Seelex 控制板（单实例常驻：会话索引 / 路由 / 租约 / 观察者扇出）

用法:
  seelex-hub [flags]
  seelex-hub debug rpc --method <name> [--params <json>]   对运行中的板子做一次线协议调用

自检:
  --version        打印两行：Version（与 seelex_tui/seelex_gui 同源）与协议版本
  --health         打印本进程自检 JSON（不抢锁、不写 endpoint；P1 仍 status=degraded）
  --help           打印本帮助后退出

运行:
  --state-dir       hub 状态目录（hub.endpoint.json / hub.lock）；缺省 %AppData%\seelex\hub
  --pipe-path       覆盖默认管道（Windows \\.\pipe\seelex-hub / Unix $XDG_RUNTIME_DIR/seelex-hub.sock）
  --debug-endpoint  debug 监听地址（只环回，如 127.0.0.1:0）；缺省**不开** debug 面，
                    endpoint 文件里也就没有 debug_endpoint
  --exit-when-drained
                    一次 board.shutdown 把在册宿主收干净之后，本进程自退（托盘"退出"的
                    级联最后一步）。关掉它 = 只收宿主、板继续常驻（本阶段的回滚口径）
  --tray            hub 持有系统托盘：打开 GUI、关闭 GUI、收掉 sessiond 或完全退出
  --gui-binary      托盘打开 GUI 的 exe；空则 SEELEX_GUI_BIN / hub 同目录
  --plugins-dir     托盘启动 GUI 时传给 -plugins 的插件根

退出码:
  0 正常 / 2 参数或装配错误 / 3 运行时未接线 / 4 本机已有另一个 hub（未改动 endpoint）

说明:
  P1 已接线：单实例锁、endpoint 发现、hello 握手、session.list / session.create /
  board.state，以及 host.register / host.heartbeat / host.event.publish / host.deregister
  （写权租约：LEASE_HELD / EPOCH_STALE / host.lease_revoked）。
  其余契约方法显式回 METHOD_NOT_IMPLEMENTED。
`)
	}
}
