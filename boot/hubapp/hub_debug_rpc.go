package hubapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/hubwire"
)

// 本文件是 debug 面的**拨号点**（P6 的 wi-p6-headless）：`seelex-hub debug rpc`
// 经 endpoint 文件里的 `debug_endpoint` 连上板子，发一帧，把原始回执交回去。
//
// 三条纪律：
//  1. **只走线协议**：连上之后照样是 hello 握手 + 一行一帧 JSONL。绕过环回直接
//     调 `application/hub` 的函数不叫 RPC（证明不了线协议通），本文件不做那种事。
//  2. 拨号、拆双工、hello 与单次回执关联都在这里完成。debug 命令是运维面的一次性
//     调用，不复用 driver/hubclient，避免整个 driver 闭包被 hub 二进制拖入。
//  3. 地址只认 endpoint 文件里写下的**实际**地址；文件里没有 debug_endpoint =
//     板子没开这个面 → 报「未开启」，不许退化去连主管道（那会让「开没开」这件事
//     再没人验证）。

// ErrDebugEndpointOff 表示板子没有开 debug 面（启动时没给 --debug-endpoint）。
//
// 它必须是**可判定**的错误而不是超时：把「没开」报成「连不上」，运维会去查防火墙。
var ErrDebugEndpointOff = errors.New("boot: 板子未开启 debug 端点")

// DebugRPCOptions 是一次 debug 调用的全部输入。
type DebugRPCOptions struct {
	// StateDir 是 install_id 与 endpoint 的派生根（与 hub 的 `--state-dir` 同口径）。
	StateDir string
	// Method 是契约方法名（合法性由 contract/hub 判，这里不再抄一张表）。
	Method string
	// Params 是参数原文（空 = `{}`）。
	Params json.RawMessage
	// ConnectTimeout 是 TCP 拨号 + hello 握手的墙钟上限（缺省 10s）。
	ConnectTimeout time.Duration
	// CallTimeout 是单条命令等回执的上限（缺省 15s）。
	CallTimeout time.Duration
	// Out 是驱动侧诊断输出（缺省丢弃）。
	Out io.Writer
}

// IsUnknownDebugMethod 判断错误链是不是「方法名不在契约方法表内」。
//
// 为什么在 boot 里转一手：`infra/` 有一条既有的依赖禁令——入口不许 import
// `contract/hub`（判据见 `test/infra_imports_test.go` 的 TestInfraDoesNotImportContractHub）。
// 入口只需要一个布尔判断，把它折在这里，入口就仍然只认 boot。
func IsUnknownDebugMethod(err error) bool {
	var unknown *contracthub.UnknownMethodError
	if errors.As(err, &unknown) {
		return true
	}
	return contracthub.IsUnknownMethod(err)
}

// DebugReply is the raw result of one debug-side protocol call.
type DebugReply struct {
	Hub    contracthub.HubUPID
	Result json.RawMessage
	Error  *contracthub.ProtocolError
}

// Failed reports whether the board explicitly rejected the command.
func (r DebugReply) Failed() bool { return r.Error != nil }

// Describe returns the protocol error message for diagnostics.
func (r DebugReply) Describe() string {
	if r.Error == nil {
		return ""
	}
	return r.Error.Message
}

// HubDebugRPC 连到本机板子的 debug 端点并执行一条命令。
//
// 错误分三类，调用方据此给退出码：ErrDebugEndpointOff / 方法名非法
// （`*contracthub.UnknownMethodError`）/ 传输错误。板子**拒绝**命令不算错误，
// 而是 DebugReply.Error。
func HubDebugRPC(ctx context.Context, options DebugRPCOptions) (DebugReply, error) {
	stateDir := strings.TrimSpace(options.StateDir)
	if stateDir == "" {
		stateDir = DefaultHubStateDir()
	}
	endpoint, err := ReadHubEndpoint(stateDir)
	if err != nil {
		return DebugReply{}, fmt.Errorf("找不到板子（state_dir=%s）：%w；先启动 seelex-hub", stateDir, err)
	}
	address := strings.TrimSpace(endpoint.DebugEndpoint)
	if address == "" {
		return DebugReply{}, fmt.Errorf("%w（%s 里没有 debug_endpoint）：启动 seelex-hub 时加 --debug-endpoint 127.0.0.1:0",
			ErrDebugEndpointOff, HubEndpointPath(stateDir))
	}
	connectTimeout := options.ConnectTimeout
	if connectTimeout <= 0 {
		connectTimeout = 10 * time.Second
	}
	callTimeout := options.CallTimeout
	if callTimeout <= 0 {
		callTimeout = 15 * time.Second
	}
	dialer := &net.Dialer{Timeout: connectTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return DebugReply{}, fmt.Errorf("连 debug 端点失败（%s）：%w", address, err)
	}
	readSide, writeSide, writeExtra, splitErr := hubwire.SplitDuplex(conn)
	if splitErr != nil {
		_ = conn.Close()
		return DebugReply{}, fmt.Errorf("拆双工失败（%s）：%w", address, splitErr)
	}
	defer func() {
		if writeExtra != nil {
			_ = writeExtra.Close()
		}
		_ = conn.Close()
	}()
	writer := contracthub.NewFrameWriter(writeSide)
	reader := contracthub.NewFrameReader(readSide)
	exchange := func(id, method string, params any) (contracthub.Frame, error) {
		frame, err := contracthub.NewRequestFrame(id, method, params)
		if err != nil {
			return contracthub.Frame{}, err
		}
		if deadline, ok := conn.(interface{ SetDeadline(time.Time) error }); ok {
			_ = deadline.SetDeadline(time.Now().Add(callTimeout))
		}
		if err := writer.WriteFrame(frame); err != nil {
			return contracthub.Frame{}, err
		}
		return reader.ReadFrame()
	}
	installID := DeriveInstallID(stateDir)
	expectedHub := endpoint.HubUPID(installID)
	hello, err := exchange("debug-hello", contracthub.MethodHello, map[string]any{
		"install_id":   installID,
		"expected_hub": expectedHub,
		"driver_id":    "seelex-hub-debug",
		"kind":         "debug",
	})
	if err != nil {
		return DebugReply{}, fmt.Errorf("debug hello 失败（%s）：%w", address, err)
	}
	if hello.Error != nil {
		return DebugReply{}, hello.Error
	}
	var welcome struct {
		Hub contracthub.HubUPID `json:"hub"`
	}
	if err := hello.DecodeResult(&welcome); err != nil {
		return DebugReply{}, fmt.Errorf("debug hello 回执无法解析: %w", err)
	}
	params := any(map[string]any{})
	if len(options.Params) > 0 {
		params = options.Params
	}
	reply, err := exchange("debug-call", options.Method, params)
	if err != nil {
		return DebugReply{}, fmt.Errorf("debug %s 失败: %w", options.Method, err)
	}
	return DebugReply{Hub: welcome.Hub, Result: reply.Result, Error: reply.Error}, nil
}
