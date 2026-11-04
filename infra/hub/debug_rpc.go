package main

// 本文件是 `seelex-hub debug rpc` 子命令（P6 的 wi-p6-headless）。
//
// 它补的缺口：`debug` / `rpc` 曾经被当成 flag 之后的位置参数忽略，于是
// `seelex-hub debug rpc --method board.state` 直接跑进了常驻服务循环（实测挂住
// 30 分钟被超时杀掉）。
//
// 边界（与 main.go 同一条铁律）：这里只有**参数解析 + 回执打印 + 退出码**。
// 拨号、hello 握手、帧编解码全在 hubapp / driver/hubclient —— 入口不许自己碰线协议，
// 也不许绕回环去调 application/hub 的函数（那不叫 RPC）；连 `contract/hub` 都不许
// import（判据见 test 包的 TestInfraDoesNotImportContractHub），所以「未知方法」
// 的判定由 hubapp.IsUnknownDebugMethod 转一手。
//
// 退出码（脚本可依赖）：
//
//	0 = 拿到**成功**回执
//	2 = 参数错误 / 方法名不在契约方法表内
//	5 = 板子未开启 debug 端点（启动时没给 --debug-endpoint）
//	6 = 连不上 / 握手失败 / 等回执超时
//	7 = 板子明确拒绝（错误帧，code 见 stderr）
import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/boot/hubapp"
)

const (
	exitDebugOff       = 5
	exitDebugTransport = 6
	exitDebugRejected  = 7
)

const debugUsageText = `seelex-hub debug —— 对**正在运行**的板子做一次线协议级调用

用法:
  seelex-hub debug rpc --method <name> [--params <json>] [--state-dir <dir>] [--timeout 8s]

说明:
  --method    契约方法名（见 contract/hub 的方法表），如 board.state / session.list
  --params    参数 JSON（缺省 {}）
  --state-dir 与板子同一口径的状态目录（读 hub.endpoint.json 的 debug_endpoint）
  --timeout   总墙钟上限（缺省 8s：debug 面不该让运维干等）

前提:
  板子必须带 --debug-endpoint 127.0.0.1:0 启动（只绑环回，无鉴权）；
  没开时本命令报「未开启」并退 5，而不是超时。

退出码: 0 成功 / 2 参数或方法名错 / 5 板子未开 debug 面 / 6 传输失败 / 7 板子拒绝
`

// runDebug 分流 debug 子命令；目前只有 rpc 一个动作。
func runDebug(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, debugUsageText)
		return exitUsage
	}
	switch args[0] {
	case "rpc":
		return runDebugRPC(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "seelex-hub debug: 未知动作 %q（只有 rpc）\n", args[0])
		fmt.Fprint(stderr, debugUsageText)
		return exitUsage
	}
}

// runDebugRPC 发一帧并把回执 JSON 打到 stdout。
func runDebugRPC(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("seelex-hub debug rpc", flag.ContinueOnError)
	fs.SetOutput(stderr)
	method := fs.String("method", "", "契约方法名（如 board.state）")
	params := fs.String("params", "", "参数 JSON（缺省 {}）")
	stateDir := fs.String("state-dir", "", "hub 状态目录（与板子同口径）；缺省 hubapp.DefaultHubStateDir")
	timeout := fs.Duration("timeout", 8*time.Second, "总墙钟上限")
	fs.Usage = func() { fmt.Fprint(stderr, debugUsageText) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return exitUsage
	}
	methodName := strings.TrimSpace(*method)
	if methodName == "" {
		fmt.Fprintln(stderr, "seelex-hub debug rpc: 缺 --method")
		fs.Usage()
		return exitUsage
	}
	if *timeout <= 0 {
		fmt.Fprintln(stderr, "seelex-hub debug rpc: --timeout 必须为正")
		return exitUsage
	}
	raw := json.RawMessage(strings.TrimSpace(*params))
	if len(raw) > 0 && !json.Valid(raw) {
		fmt.Fprintf(stderr, "seelex-hub debug rpc: --params 不是合法 JSON：%s\n", string(raw))
		return exitUsage
	}

	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	reply, err := hubapp.HubDebugRPC(ctx, hubapp.DebugRPCOptions{
		StateDir:       *stateDir,
		Method:         methodName,
		Params:         raw,
		ConnectTimeout: *timeout,
		CallTimeout:    *timeout,
	})
	elapsed := time.Since(started).Round(time.Millisecond)
	if err != nil {
		fmt.Fprintf(stderr, "seelex-hub debug rpc: %v\n", err)
		switch {
		case errors.Is(err, hubapp.ErrDebugEndpointOff):
			return exitDebugOff
		case hubapp.IsUnknownDebugMethod(err):
			// 方法名不在契约方法表内：这条在拨号前就能判，不许表现成"连不上"。
			fmt.Fprintf(stderr, "seelex-hub debug rpc: 未知方法 %q（契约方法表见 contract/hub 的方法表）\n", methodName)
			return exitUsage
		}
		fmt.Fprintf(stderr, "seelex-hub debug rpc: 传输失败（耗时 %s）\n", elapsed)
		return exitDebugTransport
	}
	if reply.Failed() {
		// 板子明确拒绝：把协议错误原样打到 stdout（是合法 JSON），便于贴进证据。
		if payload, marshalErr := json.Marshal(reply.Error); marshalErr == nil {
			writeJSON(stdout, payload)
		}
		fmt.Fprintf(stderr, "seelex-hub debug rpc: 板子拒绝了 %s：%s（板子 pid=%d，耗时 %s）\n",
			methodName, reply.Describe(), reply.Hub.PID, elapsed)
		return exitDebugRejected
	}
	writeJSON(stdout, reply.Result)
	fmt.Fprintf(stderr, "seelex-hub debug rpc: %s ok（板子 pid=%d proto=v%d，耗时 %s）\n",
		methodName, reply.Hub.PID, reply.Hub.ProtoVersion, elapsed)
	return 0
}

// writeJSON 把回执原文以缩进形式写到 stdout（原文为空时打 `{}`）。
// 缩进只影响可读性：`json.Indent` 出来的仍是同一份合法 JSON。
func writeJSON(out io.Writer, payload json.RawMessage) {
	trimmed := bytes.TrimSpace(payload)
	if len(trimmed) == 0 {
		fmt.Fprintln(out, "{}")
		return
	}
	var indented bytes.Buffer
	if err := json.Indent(&indented, trimmed, "", "  "); err != nil {
		fmt.Fprintln(out, string(trimmed))
		return
	}
	fmt.Fprintln(out, indented.String())
}
