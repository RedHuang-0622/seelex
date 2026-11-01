//go:build !windows

package server

import (
	"path/filepath"

	"testing"
)

// uniqueTestPipePath 给测试一个进程内唯一的套接字路径（t.TempDir 已保证唯一）。
func uniqueTestPipePath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "hub-test.sock")
}
