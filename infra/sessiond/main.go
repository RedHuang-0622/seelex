// seelex-sessiond 是 Seelex 会话宿主的入口：一会话一进程，--role=subsession 时
// 复用同一二进制承载 subagent / teammate（实施规格 D2）。
//
// 本文件只解析参数、装配（boot/sessiondapp）、跑起来；角色语义、装配校验与
// "插件只收窄不放宽"之类判定都在 sessiondapp，不在 infra/。
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/boot/sessiondworkerapp"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/internal/buildinfo"
	"github.com/RedHuang-0622/seelex/internal/pprofhook"
)

const (
	exitUsage    = 2
	exitNotWired = 3
)

func main() {
	fs := flag.NewFlagSet("seelex-sessiond", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	showVersion := fs.Bool("version", false, "打印 Version 与 ProtoVersion 后退出")
	showHealth := fs.Bool("health", false, "打印本进程自检 JSON 后退出（不依赖外部服务）")

	role := fs.String("role", shared.SessiondRoleSession, "session|subsession（缺省 session）")
	parentUPID := fs.String("parent-upid", "", "父会话 UPID；--role=subsession 必填")
	var parents listFlag
	fs.Var(&parents, "parents", "下级的溯源（上级会话 ID，逗号分隔或可重复；hub 按档案拉起时带入）")
	kind := fs.String("kind", sessiondapp.SessiondKindSubagent, "subagent（缺省 subagent；兼容旧值 teammate 一版）")
	persistence := fs.String("persistence", "", "ephemeral|bound（缺省 ephemeral；旧 --kind=teammate 归一为 bound）")
	roleName := fs.String("role-name", "", "subagent 角色名（权限与提示词都按它落地；--spec 里有则以 spec 为准）")
	var plugins listFlag
	fs.Var(&plugins, "plugin", "按会话插件装配，可重复；只收窄权限，绝不放宽")
	systemPromptFile := fs.String("system-prompt-file", "", "员工提示词文件（0600，读完即删；生产推荐）")
	systemPrompt := fs.String("system-prompt", "", "内联提示词；仅供调试，启动会打警告")
	toolsPolicy := fs.String("tools-policy", "", "readonly|readwrite（缺省 readonly；留空才能分辨\"没给\"与\"给了默认值\"）")
	var groups listFlag
	fs.Var(&groups, "permission-group", "逐格权限，可重复，形如 <group>:<rwx>")
	modelPolicy := fs.String("model-policy", "", "模型档位")
	specPath := fs.String("spec", "", "上述全部的打包形式（JSON）；与单参数同时出现时以它为准")

	// 宿主运行参数（P2）：数据根、承载的会话、板的管道与状态目录。
	storePath := fs.String("store", "", "数据根下的 sessions 目录（与主程序 -store 同口径）；宿主必填")
	sessionID := fs.String("session-id", "", "本进程承载的会话 ID（一会话一进程）")
	workspaceID := fs.String("workspace", "", "会话所属项目工作区 ID（M3：由 hub 随启动参数带入，对齐写作用域）")
	pipePath := fs.String("pipe-path", "", "板的管道（缺省用 internal/hubwire 的平台路径）")
	stateDir := fs.String("state-dir", "", "install_id 派生根（必须与 hub 的 --state-dir 一致）")
	// 空闲休眠（D27）：**只休眠、永不主动退出**。这里只解析时长并交给 boot，
	// 入口不做任何生命周期判断（判据只有一处：boot/sessiond_idle.go 的 idleSuspendLoop）。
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
	// pprof 构建钩子（-tags pprof）：Go 侧采样端口，与 hub/tui/gui 共用
	// internal/pprofhook；装在装配之前，保证 sessiond 启动段（spawn→装配→register）也在采样窗里。
	pprofhook.Start()
	// 阈值解析放在 boot（唯一来源）：入口只把字符串递进去，并在解析失败时显式退出。
	idleSuspendPolicy, idleErr := sessiondapp.ParseIdleSuspend(*idleSuspend)
	if idleErr != nil {
		fmt.Fprintf(os.Stderr, "seelex-sessiond: --idle-suspend=%q: %v\n", *idleSuspend, idleErr)
		os.Exit(exitUsage)
	}

	app, err := sessiondapp.RunSessiond(sessiondapp.SessiondOptions{
		Version:             buildinfo.Version,
		Role:                *role,
		ParentUPID:          *parentUPID,
		Parents:             parents,
		Kind:                *kind,
		Persistence:         *persistence,
		RoleName:            *roleName,
		Plugins:             plugins,
		SystemPromptFile:    *systemPromptFile,
		SystemPrompt:        *systemPrompt,
		ToolsPolicy:         *toolsPolicy,
		PermissionGroups:    groups,
		ModelPolicy:         *modelPolicy,
		SpecPath:            *specPath,
		StorePath:           *storePath,
		SessionID:           *sessionID,
		WorkspaceID:         *workspaceID,
		PipePath:            *pipePath,
		StateDir:            *stateDir,
		StartedAt:           startedAt,
		IdleSuspend:         idleSuspendPolicy,
		ExtraToolRegistrars: sessiondworkerapp.Registrars(),
		Out:                 os.Stdout,
		ErrOut:              os.Stderr,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "seelex-sessiond: %v\n", err)
		os.Exit(exitUsage)
	}
	defer func() {
		if err := app.Shutdown(); err != nil {
			fmt.Fprintf(os.Stderr, "seelex-sessiond: shutdown: %v\n", err)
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
			fmt.Fprintf(os.Stderr, "seelex-sessiond: health: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if err := app.Serve(); err != nil {
		fmt.Fprintf(os.Stderr, "seelex-sessiond: %v\n", err)
		if errors.Is(err, sessiondapp.ErrRuntimeNotWired) {
			os.Exit(exitNotWired)
		}
		os.Exit(1)
	}
}

// listFlag 是可重复的字符串参数（--plugin a --plugin b）。
type listFlag []string

func (l *listFlag) String() string { return strings.Join(*l, ",") }

func (l *listFlag) Set(value string) error {
	if strings.TrimSpace(value) == "" {
		return errors.New("值不得为空")
	}
	*l = append(*l, value)
	return nil
}

func usage(fs *flag.FlagSet) func() {
	return func() {
		out := os.Stdout
		_, _ = fmt.Fprint(out, `seelex-sessiond — Seelex 会话宿主（一会话一进程；subagent / teammate 复用同一二进制）

用法:
  seelex-sessiond [flags]                      # --role=session（缺省）
  seelex-sessiond --role=subsession --parent-upid=<upid> --kind=teammate [装配参数...]

自检:
  --version                  打印两行：Version（与 seelex_tui/seelex_gui 同源）与协议版本
  --health                   打印本进程自检 JSON（不依赖外部服务）
  --help                     打印本帮助后退出

角色:
  --role=session|subsession  缺省 session；subsession 才接受父与装配参数
  --parent-upid=<upid>       --role=subsession 必填（subsession 不许无父）
  --kind=subagent|teammate   缺省 subagent；只有 teammate 接受 --plugin

宿主运行（--role=session）:
  -store=<path>              数据根下的 sessions 目录（与主程序 -store 同口径）；必填
  --session-id=<id>          本进程承载的会话；必填
  --pipe-path=<path>         板的管道（缺省 <runtime>/seelex-hub.sock 或 \\.\pipe\seelex-hub）
  --state-dir=<dir>          install_id 派生根（必须与 hub 的 --state-dir 一致）
  --idle-suspend=<dur>       空闲休眠阈值（缺省 30m；0|off 关闭）
                             休眠 = 释放会话驻留（内存/会话上下文），进程、与板的连接、
                             租约与 host.register 的在册行一律保持；下一次投递自动唤醒。
                             **本进程不会因空闲退出**：关机只由 hub（host.drain / host.kill /
                             board.shutdown）或父进程发起（D27）

装配（仅 --role=subsession）:
  --plugin=<name>            可重复；工具面 = 权限面 ∩ 插件面，插件只收窄不放宽
  --system-prompt-file=<p>   0600 文件，读完即删（生产推荐）
  --system-prompt=<text>     仅调试：会暴露在进程列表，启动必打警告
  --tools-policy=readonly|readwrite   缺省 readonly
  --permission-group=<group>:<rwx>    可重复；权限位只接受 r/w/x
  --model-policy=<name>      模型档位
  --spec=<path>              以上全部的打包形式（JSON）；与单参数同时出现时以它为准

退出码:
  0 正常 / 2 参数或装配错误 / 3 运行时未接线（P0 骨架期）

说明:
  P0 只交付入口骨架；宿主主循环与 subsession 装配随 P2（wi-p2-host / wi-p2-sub）接线。
`)
	}
}
