//go:build !windows

package boot

import "io"

// pipeHandleOf 在非 Windows 上没有意义：域套接字里读与写各是一份句柄，
// 关闭一侧会直接唤醒另一侧挂起的读，不存在 Windows 上那个"取消落空"的坑。
func pipeHandleOf(_ io.ReadWriteCloser) uintptr { return 0 }

// closePipeConn 在非 Windows 上就是 conn.Close()（见 pipe_close_windows.go 的说明）。
func closePipeConn(conn io.Closer, _ uintptr, _ func(format string, args ...any)) {
	if conn != nil {
		_ = conn.Close()
	}
}
