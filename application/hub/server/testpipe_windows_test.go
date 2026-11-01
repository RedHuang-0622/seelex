//go:build windows

package server

import (
	"fmt"
	"os"
	"testing"
	"time"
)

// uniqueTestPipePath 给测试一个进程内唯一的管道名：并行测试之间不会互撞，
// 也不会碰到生产名 `\\.\pipe\seelex-hub`（碰上去会把真的 hub 顶掉）。
func uniqueTestPipePath(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf(`\\.\pipe\seelex-hub-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
}
