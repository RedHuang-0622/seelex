package boot

// fs_busy_retry.go —— "文件正被别人开着"导致的瞬时失败，重试而不是放弃。
//
// ## 为什么需要这一层
//
// Windows 上只要**别的进程/goroutine 正打开着**目标文件，`os.Remove` 与 `os.Rename`
// 就会直接失败（`ERROR_SHARING_VIOLATION` = 32 / `ERROR_LOCK_VIOLATION` = 33）。
// 而 ours 的读侧本来就充满并发读者：恢复方读 in-flight 标记、前端读 `hub.endpoint.json`
// 拨号、`seelex-status` 只看一眼、宿主子进程读完 spec 还没放手。
//
// 这些读都是**正常行为**，不该让写侧永久失败。in-flight 那次的实测代价最清楚：
// 删不掉 → 标记留下 → 下次启动判定"上一轮没跑完" → 一次**假恢复**（见
// sessiond_inflight.go 与 boot/sessiond_inflight_retry_test.go）。
//
// 读侧同样要这一层（2026-11 补齐）：写侧在 rename/remove 的瞬间，读侧裸 `os.ReadFile`
// 会直接抛 errno 32/33/5。这就是 `test/sessiond_host_test.go` 时间线用例空载 `-count=20`
// 仍红 20% 的根因（读侧有重试之前，删标记那一半早就不是问题了）。
//
// ## 边界（重要）
//
// 只重试"暂时被占"这一小撮 errno，**每个语义各用各的集合**（删除 32/33；替换 target 与
// 读取 32/33/5）。权限拒绝、磁盘满、路径不存在等**立刻上抛**——把真问题一起重试
// 200ms 再报，是"看起来好了"的典型来源，而 ours 的纪律是失败必须点名原因。
//
// 重试窗口 = 10 × 20ms = 200ms。这个量级对应"一次读盘 + 一次解析"的真实时长；
// 再长就是在掩盖持锁方的 bug，而不是吸收竞争。

import (
	"errors"
	"os"
	"syscall"
	"time"
)

const (
	// fsBusyRetryAttempts / fsBusyRetryDelay 是"被占用"的重试窗口（共 200ms）。
	fsBusyRetryAttempts = 10
	fsBusyRetryDelay    = 20 * time.Millisecond
)

// fsBusyErrnos 是"删除被占用文件"在 Windows 上的两个 errno（实测：remove 一个被打开的
// 文件得到 `ERROR_SHARING_VIOLATION` = "being used by another process"）。
var fsBusyErrnos = []syscall.Errno{
	32, // ERROR_SHARING_VIOLATION
	33, // ERROR_LOCK_VIOLATION
}

// fsRenameBusyErrnos 是"原子替换被占用目标"额外会遇到的 errno。
//
// 5（ERROR_ACCESS_DENIED）是**实测**出来的，不是猜的：`os.Rename` 在 Windows 上走
// `MoveFileEx(MOVEFILE_REPLACE_EXISTING)`，目标文件被别人打开（未给 FILE_SHARE_DELETE）时
// 返回的是 "Access is denied"，而不是共享冲突。判据见
// `TestRenameSurvivesConcurrentReader`——只认 32/33 时它在 0.14s 就失败。
//
// 把 5 也纳入不会掩盖真权限问题：重试窗口结束后仍然返回**同一个**错误，只是晚 200ms。
var fsRenameBusyErrnos = []syscall.Errno{
	32, // ERROR_SHARING_VIOLATION
	33, // ERROR_LOCK_VIOLATION
	5,  // ERROR_ACCESS_DENIED（rename 覆盖被打开的目标）
}

// fsReadBusyErrnos 是"读一个正被写侧动着的文件"会遇到的 errno。
//
// 32/33 与删除语义相同；5 也是**实测**的：写侧 rename 覆盖/remove 的瞬间去 `open`，
// 拿到的是 "Access is denied" 而不是共享冲突（空载 `-count=20` 复现时间线用例时，
// 4 次红里 3 次 errno 32、1 次 errno 5）。判据见
// `TestReadInflightSurvivesConcurrentWriter`——只认 32/33 时它几十毫秒内就红。
//
// 读侧的 5 与删除语义的 5 不是一回事：删除遇到 5 多半是只读属性/权限，重试没用；
// 读遇到 5 是"目标正在被替换"的瞬时态，重试必然过去。所以两边各用各的集合。
var fsReadBusyErrnos = []syscall.Errno{
	32, // ERROR_SHARING_VIOLATION
	33, // ERROR_LOCK_VIOLATION
	5,  // ERROR_ACCESS_DENIED（open 一个正在被替换的目标）
}

// isFileBusy 判断错误是不是"暂时被别人占用"（删除语义）。
func isFileBusy(err error) bool {
	return matchesBusyErrno(err, fsBusyErrnos)
}

// isReadBusy 判断错误是不是"目标暂时被别人动着手"（读语义）。
func isReadBusy(err error) bool {
	return matchesBusyErrno(err, fsReadBusyErrnos)
}

// isRenameBusy 判断错误是不是"目标暂时被别人占用"（替换语义）。
func isRenameBusy(err error) bool {
	return matchesBusyErrno(err, fsRenameBusyErrnos)
}

// matchesBusyErrno 是上面两条判据的共同实现。
func matchesBusyErrno(err error, busy []syscall.Errno) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	for _, candidate := range busy {
		if errno == candidate {
			return true
		}
	}
	return false
}

// retryWhileBusy 只在"暂时被占用"上重试，其它错误立刻返回（不吞）。
func retryWhileBusy(operation func() error, busy func(error) bool) error {
	var err error
	for attempt := 0; attempt < fsBusyRetryAttempts; attempt++ {
		err = operation()
		if err == nil || !busy(err) {
			return err
		}
		time.Sleep(fsBusyRetryDelay)
	}
	return err
}

// readFileWithRetry 读一个文件：占用时重试；
//
// 读侧为什么也要这把尺：写侧（rename 覆盖 / remove）早就重试了，读侧却裸 `os.ReadFile`
// 的话，一次瞬时 errno 就变成"恢复方读不到 in-flight 标记"，而读侧**本来就会**和写侧并发——
// 时间线用例间歇红报的正是这条。窗口与退避沿用上面的常量，不再造第二套数字。
func readFileWithRetry(path string) ([]byte, error) {
	var payload []byte
	err := retryWhileBusy(func() error {
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		payload = data
		return nil
	}, isReadBusy)
	if err != nil {
		return nil, err
	}
	return payload, nil
}

// removeWithRetry 删一个文件：占用时重试；文件本来就不在也算成功（幂等）。
//
// 幂等是刻意的：调用方大多在"清理自己刚用过的一次性文件"，文件不在了正是它想要的结果，
// 把它报成错误只会训练人忽略这条日志。
func removeWithRetry(path string) error {
	return retryWhileBusy(func() error {
		err := os.Remove(path)
		if err == nil || os.IsNotExist(err) {
			return nil
		}
		return err
	}, isFileBusy)
}

// renameWithRetry 原子替换一个文件：占用时重试。
//
// 为什么替换也要重试：`hub.endpoint.json` 的发布就是 rename——**读者越多，越容易失败**，
// 而它失败的直接后果是"hub 起来了但前端连不上"。
func renameWithRetry(from, to string) error {
	return retryWhileBusy(func() error { return os.Rename(from, to) }, isRenameBusy)
}
