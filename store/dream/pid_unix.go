//go:build !windows

package dream

import storeroot "github.com/RedHuang-0622/seelex/store/root"

// pidAlive 判断租约记录中的 PID 是否仍存活。
// 遵循 AGENTS §8 单一实现纪律：直接委托给 store/root.ProcessAlive
// （Unix 下使用 signal 0 探测进程存活，不重复实现）。
func pidAlive(pid int) bool {
	return storeroot.ProcessAlive(pid)
}
