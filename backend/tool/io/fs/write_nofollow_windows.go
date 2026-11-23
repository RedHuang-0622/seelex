//go:build windows

package fs

import "os"

// writeFileNoFollow（Windows）：没有 O_NOFOLLOW 可用，写前已做 reparseGuard
// 形态复检（同判据），这里保持常规写入。残余窗口 = 复检到打开之间的一次换装，
// 属 plan 步骤 7 的登记余项（handle 级 FILE_FLAG_OPEN_REPARSE_POINT 链路）。
func writeFileNoFollow(path string, content []byte) error {
	return os.WriteFile(path, content, 0o644)
}
