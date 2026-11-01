//go:build !windows

package server

import "io"

// splitDuplex 在 Unix 上**不拆**：`os.File` 的读与写各是一次 read(2)/write(2)
// 系统调用，没有共享的偏移状态（`-race` 也不会报），拆开只会多一份句柄要管。
// 返回 nil 的 extra 表示"没有额外句柄要关"。
func splitDuplex(conn io.ReadWriteCloser) (io.Reader, io.Writer, io.Closer, error) {
	return conn, conn, nil, nil
}
