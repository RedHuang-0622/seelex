// Package server 的传输层辅助：把一条双工连接拆成「读侧 + 写侧」。
package server

import (
	"io"

	"github.com/RedHuang-0622/seelex/internal/hubwire"
)

// SplitDuplex 把一条双工连接拆成读侧与写侧，并返回需要额外关闭的句柄（可能是 nil）。
//
// 为什么客户端也要拆：宿主同样是"一条连接上边读下行命令、边写回执/append"。
// Windows 上 `internal/poll` 为同一个 poll.FD 维护一个偏移字段，读与写并发会
// 踩同一块内存（`go test -race` 报在 `internal/poll.(*FD).addOffset`）。
// 拆法只在 Windows 上真的复制句柄（见 duplex_windows.go），Unix 原样返回。
func SplitDuplex(conn io.ReadWriteCloser) (io.Reader, io.Writer, io.Closer, error) {
	return hubwire.SplitDuplex(conn)
}
