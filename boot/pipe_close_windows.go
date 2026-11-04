//go:build windows

package boot

import (
	"io"

	"github.com/RedHuang-0622/seelex/internal/hubwire"
)

// 兼容面（T1）：平台实现已迁到 internal/hubwire。这里的两个包装只保留一层
// 直取，不得再写取消、重试或句柄语义。新调用方应直接使用 hubwire。
func pipeHandleOf(conn io.ReadWriteCloser) uintptr {
	return hubwire.PipeHandleOf(conn)
}

func closePipeConn(conn io.Closer, handle uintptr, logf func(format string, args ...any)) {
	hubwire.CloseConnection(conn, handle, logf)
}
