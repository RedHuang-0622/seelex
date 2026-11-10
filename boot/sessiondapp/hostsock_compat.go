package sessiondapp

import (
	"strings"

	"github.com/RedHuang-0622/seelex/internal/hostlink"
)

// hostsock_compat.go —— 宿主侧板连接的兼容面。
//
// 实现随 M2（docs/2026-11-10-gui-slimming/plan.md）下沉 internal/hostlink：
// 编排面（boot/supervisorapp）需要同一条 hello + call 链路，但不得为此链接
// sessiond 的实现。本文件只保留旧名字；死亡条件：sessiondapp 内部调用点直连
// hostlink 后删除（台账见 docs/2026-11-10-gui-slimming/code-changes.md）。

type (
	// HostConnOptions 是导出的连接输入形状（supervisor 消费）。
	HostConnOptions = hostlink.ConnOptions
	hostConnOptions = hostlink.ConnOptions
	// HostConn 是导出的 sessiond-to-hub 连接。
	HostConn = hostlink.Conn
	hostConn = hostlink.Conn
	// HostHelloInfo 是导出的兼容矩阵输入。
	HostHelloInfo = hostlink.HelloInfo
	hostHelloInfo = hostlink.HelloInfo
)

// ErrHubUnreachable 是"连不上板"的显式判据（实现见 hostlink）。
var ErrHubUnreachable = hostlink.ErrHubUnreachable

// ErrHubClosed 表示连接已被任一端关闭。
var ErrHubClosed = hostlink.ErrHubClosed

// ProtocolErrorOf 把错误拆成协议码与文案（实现见 hostlink）。
var ProtocolErrorOf = hostlink.ProtocolErrorOf

// dialHub 连上板并完成 hello 握手（诊断日志保持 "[sessiond]" 前缀）。
func dialHub(opts hostConnOptions) (*hostConn, error) {
	opts.LogPrefix = "sessiond"
	return hostlink.Dial(opts)
}

// DialHost connects to a hub and completes the host hello handshake.
func DialHost(opts HostConnOptions) (*HostConn, error) {
	return dialHub(opts)
}

// isProtocolCode 判断错误是否带某个协议码。
func isProtocolCode(err error, code string) bool {
	got, _, ok := ProtocolErrorOf(err)
	return ok && strings.EqualFold(got, code)
}
