// seelex-dot-sessiond 是 Dot 纯聊天管家的入口（v30，docs/arch/dots-v2-session-centric-im.md
// D8/S15）：一会话一常驻进程，与承载 WorkerAgent / 普通工程会话的 seelex-sessiond
// 在进程名上直观区分（任务管理器 / ps 一眼可辨）。
//
// 100% 复用 boot/sessiondapp.RunSessiond 内核（严禁复制第二份宿主代码）：本文件只
// 解析参数；角色语义、纯管家工具白名单（物理拔手，零代码读写/终端工具）与装配校验
// 全在 sessiondapp。
//
// 装配只接受 Dot master 形态（--spec 的 dot 段必填）；跨会话操作（派发 Worker、
// 传唤其它 Dot）一律经 tool calling → seelex-hub 路由，本进程不直接写其它会话磁盘。
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/internal/buildinfo"
	"github.com/RedHuang-0622/seelex/internal/pprofhook"
)

const (
	exitUsage = 2
)

func main() {
	fs := flag.NewFlagSet("seelex-dot-sessiond", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	showVersion := fs.Bool("version", false, "打印 Version 与 ProtoVersion 后退出")
	showHealth := fs.Bool("health", false, "打印本进程自检 JSON 后退出（不依赖外部服务）")

	role := fs.String("role", shared.SessiondRoleDotSession, "dot-session（唯一取值；进程身份即角色）")
	specPath := fs.String("spec", "", "Dot master 装配 spec（JSON，dot 段必填；读完即删）")

	// 宿主运行参数（与 seelex-sessiond 同口径）。
	storePath := fs.String("store", "", "数据根下的 sessions 目录（与主程序 -store 同口径）；必填")
	sessionID := fs.String("session-id", "", "本进程承载的会话 ID（一会话一进程）")
	workspaceID := fs.String("workspace", "", "会话所属项目工作区 ID（保留；Dot 管家不挂代码工作区）")
	pipePath := fs.String("pipe-path", "", "板的管道（缺省用 internal/hubwire 的平台路径）")
	stateDir := fs.String("state-dir", "", "install_id 派生根（必须与 hub 的 --state-dir 一致）")
	idleSuspend := fs.String("idle-suspend", sessiondapp.DefaultIdleSuspend.String(),
		"空闲休眠阈值（缺省 30m；0|off 关闭）：休眠=释放会话驻留，进程/连接/租约/在册表保持")
	startedAt := time.Now()

	fs.Usage = usage(fs)
	if err := fs.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		os.Exit(exitUsage)
	}
	pprofhook.Start()
	if *role != shared.SessiondRoleDotSession {
		fmt.Fprintf(os.Stderr, "seelex-dot-sessiond: --role=%q 非法：本进程只承载 dot-session（工程会话请用 seelex-sessiond）\n", *role)
		os.Exit(exitUsage)
	}
	idleSuspendPolicy, idleErr := sessiondapp.ParseIdleSuspend(*idleSuspend)
	if idleErr != nil {
		fmt.Fprintf(os.Stderr, "seelex-dot-sessiond: --idle-suspend=%q: %v\n", *idleSuspend, idleErr)
		os.Exit(exitUsage)
	}

	app, err := sessiondapp.RunSessiond(sessiondapp.SessiondOptions{
		Version:            buildinfo.Version,
		Role:               *role,
		SpecPath:           *specPath,
		StorePath:          *storePath,
		SessionID:          *sessionID,
		WorkspaceID:        *workspaceID,
		PipePath:           *pipePath,
		StateDir:           *stateDir,
		StartedAt:          startedAt,
		IdleSuspend:        idleSuspendPolicy,
		DotMasterHook:      dotMasterHook,
		DotDigestRefresher: refreshDotOwnershipDigestsHook,
		Out:                os.Stdout,
		ErrOut:             os.Stderr,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "seelex-dot-sessiond: %v\n", err)
		os.Exit(exitUsage)
	}
	defer func() {
		if err := app.Shutdown(); err != nil {
			fmt.Fprintf(os.Stderr, "seelex-dot-sessiond: shutdown: %v\n", err)
		}
	}()

	switch {
	case *showVersion:
		if err := sessiondapp.WriteVersion(os.Stdout, buildinfo.Version); err != nil {
			os.Exit(1)
		}
		return
	case *showHealth:
		if err := app.Health().WriteJSON(os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "seelex-dot-sessiond: health: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if err := app.Serve(); err != nil {
		fmt.Fprintf(os.Stderr, "seelex-dot-sessiond: %v\n", err)
		os.Exit(1)
	}
}

func usage(fs *flag.FlagSet) func() {
	return func() {
		out := os.Stdout
		_, _ = fmt.Fprint(out, `seelex-dot-sessiond — Seelex Dot 纯聊天管家宿主（一会话一常驻进程；工具面零代码读写）

用法:
  seelex-dot-sessiond --spec=<path> --store=<path> --session-id=<id> [flags...]

自检:
  --version                  打印两行：Version（与 seelex-sessiond 同源）与协议版本
  --health                   打印本进程自检 JSON（不依赖外部服务）
  --help                     打印本帮助后退出

身份:
  --role=dot-session         唯一取值（本二进制只承载 Dot 管家会话）
  --spec=<path>              Dot master 装配 spec（dot 段必填；0600，读完即删）

宿主运行:
  -store=<path>              数据根下的 sessions 目录（与主程序 -store 同口径）；必填
  --session-id=<id>          本进程承载的会话；必填
  --pipe-path=<path>         板的管道（缺省 <runtime>/seelex-hub.sock 或 \\.\pipe\seelex-hub）
  --state-dir=<dir>          install_id 派生根（必须与 hub 的 --state-dir 一致）
  --idle-suspend=<dur>       空闲休眠阈值（缺省 30m；0|off 关闭）

工具面（物理拔手）:
  白名单 = im_send / media_parse / memory_* / get_time / 会话读面（read_tool_result
  / read_plan / read_compressed_turn / search_history / compact_context）/ ask_approve。
  read_file / write_file / edit_file / bash / glob / grep_search / computer_* 等
  工程工具在本进程注册表里不存在——看代码/改代码一律经 Hub 派发 WorkerAgent。

退出码:
  0 正常 / 2 参数或装配错误
`)
	}
}
