package server

import (
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
)

// LoopbackDefaultAddress 是 debug 监听面的缺省绑定地址（端口由系统分配）。
//
// 为什么是 127.0.0.1:0 而不是 `\\.\pipe\...`：debug 面要给运维/驱动一个
// **可以自己在命令行里验证一次线协议**的入口（`seelex-hub debug rpc`），
// 而 TCP 的 0 端口能让系统分配真实端口——于是"端点文件里的地址是不是真的在听"
// 变成一件可核对的事实，而不是我们自己写下去的字符串。
const LoopbackDefaultAddress = "127.0.0.1:0"

// 环回违规的错误判据（启动流程靠它区分"参数写错"与"端口被占"）。
var (
	// ErrLoopbackAddrEmpty 表示给了空地址（关掉 debug 面应当**不传**这个开关）。
	ErrLoopbackAddrEmpty = errors.New("hub/server: debug 监听地址为空")
	// ErrNotLoopback 表示地址不是环回：debug 面没有鉴权，绑到外网等于把板子交出去。
	ErrNotLoopback = errors.New("hub/server: debug 监听地址不是环回")
)

// NormalizeLoopbackAddr 校验并归一化 debug 监听地址，只接受环回。
//
// 接受：`127.0.0.1:0`、`127.0.0.1:52341`、`[::1]:0`、`:7700`（缺 host 视为 127.0.0.1）。
// 拒绝：空、`0.0.0.0:...`、`[::]:...`、局域网/公网地址、`localhost`（会解析成多个
// 地址，落哪个不确定——debug 面宁可不猜）。
func NormalizeLoopbackAddr(addr string) (string, error) {
	trimmed := strings.TrimSpace(addr)
	if trimmed == "" {
		return "", ErrLoopbackAddrEmpty
	}
	host, port, err := net.SplitHostPort(trimmed)
	if err != nil {
		return "", fmt.Errorf("hub/server: debug 监听地址 %q 不是 host:port: %w", trimmed, err)
	}
	if strings.TrimSpace(host) == "" {
		host = "127.0.0.1"
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return "", fmt.Errorf("%w: %q 必须是 IP 字面量（用 127.0.0.1 / ::1）", ErrNotLoopback, addr)
	}
	if !ip.IsLoopback() {
		return "", fmt.Errorf("%w: %q（只允许 127.0.0.1 / ::1；debug 面无鉴权）", ErrNotLoopback, addr)
	}
	if port != "" {
		number, convErr := strconv.Atoi(port)
		if convErr != nil || number < 0 || number > 65535 {
			return "", fmt.Errorf("hub/server: debug 监听端口 %q 非法（0-65535）", port)
		}
	}
	return net.JoinHostPort(host, port), nil
}

// ListenLoopback 在环回地址上监听 TCP，返回与管道路径同一个 Listener 接口。
//
// 与 Listen 的关系：**复用接口与帧协议，不复用地址解析**——Listen 的地址是
// 平台管道路径，这里的地址是 IP:端口。Accept 交出的字节流与命名管道那一侧完全
// 同形（一行一帧 JSONL），所以 server.go 一个字节都不用改就能在两条传输上服务。
func ListenLoopback(addr string) (Listener, error) {
	normalized, err := NormalizeLoopbackAddr(addr)
	if err != nil {
		return nil, err
	}
	inner, err := net.Listen("tcp", normalized)
	if err != nil {
		return nil, fmt.Errorf("hub/server: listen %q: %w", normalized, err)
	}
	return &loopbackListener{inner: inner}, nil
}

// loopbackListener 是 TCP 监听端；Addr() 返回**系统分配之后**的真实地址。
type loopbackListener struct {
	inner net.Listener
}

func (l *loopbackListener) Addr() string { return l.inner.Addr().String() }

func (l *loopbackListener) Accept() (io.ReadWriteCloser, error) {
	for {
		conn, err := l.inner.Accept()
		if err != nil {
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				return nil, err
			}
			return nil, ErrListenerClosed
		}
		// 双保险：即便绑定地址被改坏，也只服务环回来源（debug 面没有鉴权）。
		if remote, ok := conn.RemoteAddr().(*net.TCPAddr); !ok || !remote.IP.IsLoopback() {
			_ = conn.Close()
			continue
		}
		return conn, nil
	}
}

func (l *loopbackListener) Close() error {
	if err := l.inner.Close(); err != nil {
		return fmt.Errorf("hub/server: close listener: %w", err)
	}
	return nil
}
