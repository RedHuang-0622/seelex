//go:build !windows

package boot

import (
	"io"

	"github.com/RedHuang-0622/seelex/internal/hubwire"
)

// 兼容面（T1）：平台实现已迁到 internal/hubwire；这里只保留一层直取。
func pipeHandleOf(conn io.ReadWriteCloser) uintptr { return hubwire.PipeHandleOf(conn) }

func closePipeConn(conn io.Closer, _ uintptr, _ func(format string, args ...any)) {
	hubwire.CloseConnection(conn, 0, nil)
}
