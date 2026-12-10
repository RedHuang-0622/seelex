// seelex-dot-sessiond 是 Dot 纯聊天管家入口（薄壳：flag/--role 闸/自检；装配在 boot/dotsessiondapp）。
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/RedHuang-0622/seelex/boot/dotsessiondapp"
	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/internal/buildinfo"
	"github.com/RedHuang-0622/seelex/internal/pprofhook"
)

const exitUsage = 2

func main() {
	fs := flag.NewFlagSet("seelex-dot-sessiond", flag.ContinueOnError)
	showVersion := fs.Bool("version", false, "打印 Version 与 ProtoVersion 后退出")
	showHealth := fs.Bool("health", false, "打印本进程自检 JSON 后退出（不依赖外部服务）")
	role := fs.String("role", shared.SessiondRoleDotSession, "dot-session（唯一取值；进程身份即角色）")
	specPath := fs.String("spec", "", "Dot master 装配 spec（JSON，dot 段必填；读完即删）")
	storePath := fs.String("store", "", "数据根下的 sessions 目录（与主程序 -store 同口径）；必填")
	sessionID := fs.String("session-id", "", "本进程承载的会话 ID（一会话一进程）")
	workspaceID := fs.String("workspace", "", "会话所属项目工作区 ID（保留；Dot 管家不挂代码工作区）")
	pipePath := fs.String("pipe-path", "", "板的管道（缺省用 internal/hubwire 的平台路径）")
	stateDir := fs.String("state-dir", "", "install_id 派生根（必须与 hub 的 --state-dir 一致）")
	idleSuspend := fs.String("idle-suspend", sessiondapp.DefaultIdleSuspend.String(), "空闲休眠阈值（缺省 30m；0|off 关闭）")
	startedAt := time.Now()
	fs.Usage = dotsessiondapp.Usage(os.Stdout)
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
	idle, idleErr := sessiondapp.ParseIdleSuspend(*idleSuspend)
	if idleErr != nil {
		fmt.Fprintf(os.Stderr, "seelex-dot-sessiond: --idle-suspend=%q: %v\n", *idleSuspend, idleErr)
		os.Exit(exitUsage)
	}
	app, err := dotsessiondapp.Run(dotsessiondapp.Options{Version: buildinfo.Version, Role: *role,
		SpecPath: *specPath, StorePath: *storePath, SessionID: *sessionID, WorkspaceID: *workspaceID,
		PipePath: *pipePath, StateDir: *stateDir, StartedAt: startedAt, IdleSuspend: idle, Out: os.Stdout, ErrOut: os.Stderr})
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
