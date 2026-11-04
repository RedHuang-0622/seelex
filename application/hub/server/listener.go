package server

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/RedHuang-0622/seelex/internal/hubwire"
)

// Listener 是 hub 的传输层监听端（决策 D7：Windows 命名管道 / Unix 域套接字）。
//
// 抽象只到这里：Accept 交出一个「一行一帧 JSON」的双向字节流，
// 帧编解码与协议语义都在 contract/hub 与本包的 server.go，不落在传输层。
type Listener interface {
	// Accept 阻塞到有客户端连上。Close 之后一律返回 ErrListenerClosed。
	Accept() (io.ReadWriteCloser, error)
	// Addr 返回人可读的管道名/套接字路径（写日志与 endpoint 文件用）。
	Addr() string
	// Close 停止监听；幂等。
	Close() error
}

// ErrListenerClosed 是「监听端已被本进程关掉」的显式判据。
//
// 为什么要有这个哨兵：Serve 的正常退出路径就是 Close，把它和真正的
// accept 失败（句柄坏了、路径非法）混在一起会让启动脚本以为 hub 崩了。
var ErrListenerClosed = errors.New("hub/server: listener closed")

// Listen 在给定路径上监听。path 的形态由平台决定：
//
//	Windows：`\\.\pipe\<name>`（命名管道）
//	Unix   ：`<dir>/<name>.sock`（域套接字）
//
// 两步失败是显式的：路径非法 / 没有权限在 Listen 阶段就报错，
// 不留给 Accept 去踩（否则调用方会拿到一个永远 Accept 不到监听端）。
func Listen(path string) (Listener, error) { return listenPipe(path) }

// Dial 连到上面的监听端。timeout 是「等 hub 把管道实例准备好」的上限。
//
// 为什么需要重试：命名管道是「一个客户端一个实例」，服务端在两次
// CreateNamedPipe 之间有一瞬没有实例存在，此时 CreateFile 会拿到
// ERROR_FILE_NOT_FOUND / ERROR_PIPE_BUSY。这不是故障，是管道模型的常态。
func Dial(ctx context.Context, path string, timeout time.Duration) (io.ReadWriteCloser, error) {
	return hubwire.Dial(ctx, path, timeout)
}

// DefaultPipePath 返回本平台的默认管道路径（实施规格 §1 D7 冻结取值）。
func DefaultPipePath() string { return hubwire.DefaultPipePath() }
