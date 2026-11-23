//go:build !windows

package fs

import (
	"os"
	"syscall"
)

// writeFileNoFollow 以 O_NOFOLLOW 打开写入（POSIX）：终件在打开瞬间已是符号
// 链接时内核直接拒绝（ELOOP）——"换装窗口"在内核边界闭合，不是靠检查后落盘。
func writeFileNoFollow(path string, content []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return err
	}
	if _, err := file.Write(content); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}
