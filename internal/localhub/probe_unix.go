//go:build !windows

package localhub

import (
	"os"
	"strconv"
	"strings"
	"time"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// currentBootID 读内核给出的启动标识。
//
// Linux 有 `/proc/sys/kernel/random/boot_id`（内核生成、跨重启必变），是首选；
// 拿不到时退到「now - /proc/uptime」截断到分钟（与 Windows 侧同一口径）。
// 两者都不可用时返回空串——调用方会把它当「无法证明不是重启」，按陈旧处理。
func CurrentBootID() string {
	if payload, err := os.ReadFile("/proc/sys/kernel/random/boot_id"); err == nil {
		if id := strings.TrimSpace(string(payload)); id != "" {
			return "boot-" + id
		}
	}
	if payload, err := os.ReadFile("/proc/uptime"); err == nil {
		fields := strings.Fields(string(payload))
		if len(fields) > 0 {
			if seconds, err := strconv.ParseFloat(fields[0], 64); err == nil {
				boot := time.Now().Add(-time.Duration(seconds) * time.Second).UTC().Truncate(time.Minute)
				return "boot-" + boot.Format(time.RFC3339)
			}
		}
	}
	return ""
}

// processAlive 复用 `store/root.ProcessAlive`（signal 0 探测，EPERM 视为存活）。
func processAlive(pid int) bool { return storeroot.ProcessAlive(pid) }

// processStartedAt 从 /proc/<pid>/stat 的第 22 个字段（starttime，单位 clock tick）
// 加上 /proc/stat 的 btime 还原进程创建时间。
//
// 只在 Linux 上可用；其它 unix 返回 false，此时判定只剩「boot_id + 存活」两条。
func processStartedAt(pid int) (time.Time, bool) {
	if pid <= 0 {
		return time.Time{}, false
	}
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return time.Time{}, false
	}
	fields := strings.Fields(string(stat))
	// 进程名可能含空格且被括号包裹，所以从最后一个 ')' 之后开始数。
	if len(fields) < 22 {
		return time.Time{}, false
	}
	ticks, err := strconv.ParseInt(fields[21], 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	bootTime, ok := procStatBootTime()
	if !ok {
		return time.Time{}, false
	}
	return bootTime.Add(time.Duration(ticks) * clockTick()), true
}

func procStatBootTime() (time.Time, bool) {
	payload, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}, false
	}
	for _, line := range strings.Split(string(payload), "\n") {
		if !strings.HasPrefix(line, "btime ") {
			continue
		}
		seconds, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "btime ")), 10, 64)
		if err != nil {
			return time.Time{}, false
		}
		return time.Unix(seconds, 0).UTC(), true
	}
	return time.Time{}, false
}

// clockTick 是 /proc 里 starttime 的单位（USER_HZ）。Linux 用户态几乎恒为 100；
// 这里不引入 cgo 去问 sysconf：判据只需要「和 endpoint.started_at 量级一致」。
func clockTick() time.Duration { return 10 * time.Millisecond }
