//go:build windows

package server

import (
	"io"
	"os"

	"golang.org/x/sys/windows"
)

// splitDuplex 把一条连接到拆成「读句柄 + 写句柄」，让回执/推送与读循环各用一份。
//
// 为什么 Windows 上必须拆：`os.NewFile` 把命名管道也当"文件"（`poll.FD.isFile=true`），
// 而 `internal/poll` 为**同一个** poll.FD 维护一个 int64 偏移字段，Read 与 Write
// 各自读写它却互不排斥。一条连接上"边读命令、边写推送"就会踩到这块共享内存——
// `go test -race` 会把它报在 `internal/poll.(*FD).addOffset`（本工作项实测到）。
// 复制一份句柄之后两个方向各有自己的 poll.FD，共享状态就没了；管道本身是双工的，
// 两份句柄指向同一个实例，语义不变。
//
// 复制的句柄必须在连接结束时关掉（返回的 extra），否则就是句柄泄漏。
func splitDuplex(conn io.ReadWriteCloser) (io.Reader, io.Writer, io.Closer, error) {
	file, ok := conn.(*os.File)
	if !ok {
		return conn, conn, nil, nil
	}
	process := windows.CurrentProcess()
	var duplicate windows.Handle
	err := windows.DuplicateHandle(process, windows.Handle(file.Fd()), process,
		&duplicate, 0, false, windows.DUPLICATE_SAME_ACCESS)
	if err != nil {
		return conn, conn, nil, err
	}
	writeSide := os.NewFile(uintptr(duplicate), file.Name()+"#write")
	if writeSide == nil {
		_ = windows.CloseHandle(duplicate)
		return conn, conn, nil, os.ErrInvalid
	}
	return file, writeSide, writeSide, nil
}
