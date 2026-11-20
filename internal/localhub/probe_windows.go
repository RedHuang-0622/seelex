//go:build windows

package localhub

import (
	"time"

	"golang.org/x/sys/windows"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// currentBootID 用「开机时长」反推本次启动的时刻，作为这台机器的启动标识。
//
// 为什么不用随机数：boot_id 要回答的是「机器重启过没有」。随机数每次进程启动都变，
// 会让所有残留 endpoint 都变成"陈旧"（于是 PID 复用检测反而不起作用）；用开机
// 时刻则在整次开机内恒定、重启后必变。截断到分钟是为了吸收两次调用之间的抖动
// （GetTickCount64 是毫秒级，跨分钟边界会差 60 秒，那会把本机误判成重启过）。
func CurrentBootID() string {
	boot := time.Now().Add(-windows.DurationSinceBoot()).UTC().Truncate(time.Minute)
	return "boot-" + boot.Format(time.RFC3339)
}

// processAlive 复用数据根锁那套判活口径（`store/root.ProcessAlive`）：
// 不看 PID 是否被占用，而是问内核「这个进程终结了没」。仓内已有这条实现，
// 不另造第二套（实施规格 §3.5 明确要求）。
func processAlive(pid int) bool { return storeroot.ProcessAlive(pid) }

// processStartedAt 返回 pid 的进程创建时间。它是「PID 复用」的判据：
// PID 会复用，进程创建时间不会。
func processStartedAt(pid int) (time.Time, bool) {
	if pid <= 0 {
		return time.Time{}, false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return time.Time{}, false
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil {
		return time.Time{}, false
	}
	nanos := creation.Nanoseconds()
	if nanos <= 0 {
		return time.Time{}, false
	}
	return time.Unix(0, nanos).UTC(), true
}
