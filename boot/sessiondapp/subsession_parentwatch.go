package sessiondapp

// subsession_parentwatch.go — **子侧兜底**：父被强杀时，子进程自己发现并退场（wi-m1c-reap）。
//
// 为什么这条兜底必须有：父进程被 `taskkill /F`、崩溃或断电时，父侧的收尸代码
// （drain → reapSubsessions、Kill → KillAll）一行都跑不到——那些路径都要求"父还有机会
// 执行 Go 代码"。能在这条路径上起作用的只有两件事：
//
//	① 父持有的 Job（`subsession_spawn.go` 的 ProcessTree）：OS 关句柄时带走子进程，
//	   Windows 才成立，且 Job 建不出来就退化；
//	② **子进程自己**定期复查父 PID（本文件）：父没了就自我 drain 退出。
//
// 两者不重复，是两条独立的事实来源：① 是立刻的、OS 级的；② 慢一个轮询周期，但跨平台、
// 且在 Job 退化（非 Windows / 组策略禁 Job）时仍然成立。只有①时"Job 不可用"就等于
// 没有兜底；只有②时 POSIX 上也能做到"父死子亡"。
//
// 不做什么：不改父侧的收尸语义（drain/Shutdown、Kill/KillAll 原样），也不假装②能
// 追上①的即时性——轮询有延迟，注释与回显里都写明。
//
// 判活的实现不另造：用同包既有的 `processAlive`（`hub_probe_{windows,unix}.go`），
// 它落在 `store/root.ProcessAlive` 上——Windows 口径是「问内核这个进程终结了没」
// （OpenProcess(SYNCHRONIZE) + WaitForSingleObject），不是「OpenProcess 成功即活着」
// （后者把"已终结但句柄还在"读成活着，数据根锁那次事故就是这个口径）。

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// subsessionParentPollInterval 是子进程复查父 PID 的间隔。
//
// 取 1 秒：验收条款是"父被强杀后 5 秒内子进程从进程表消失"，轮询要比它快一个量级；
// 一次复查只是一次 OpenProcess + WaitForSingleObject(0)，代价可以忽略。
const subsessionParentPollInterval = time.Second

// parentPIDFromUPIDKey 从 `UPID.Key()`（`<sid>|e<epoch>|p<pid>|<startedAt>`）里取父 PID。
//
// 用 Key() 而不是 String()：后者把会话 ID 截成 8 位，且时间用 RFC3339（秒级），
// 两处都是**给人看**的形状。这里只要那一格 pid，认 `p<digits>` 而不用 strings.SplitN
// 的下标：会话 ID 里若出现分隔符，按下标取会把 pid 读成 0，而"读成 0"会被静默当成
// "不监控"——那是这个文件最坏的一种失效（明明配了父身份却没人盯）。
func parentPIDFromUPIDKey(key string) int {
	for _, field := range strings.Split(key, "|") {
		rest, ok := strings.CutPrefix(field, "p")
		if !ok || rest == "" {
			continue
		}
		pid, err := strconv.Atoi(rest)
		if err != nil || pid <= 0 {
			continue
		}
		return pid
	}
	return 0
}

// watchParentProcess 启动父存活监控：返回 stop（Serve 退出时调）与 done（goroutine 收尾，
// 父消失导致的自我退出也走它）。
//
// 只有 `--role=subsession` 的进程会调它：session 宿主没有父，盯谁都说不通。
func (a *SessiondApp) watchParentProcess() (stop func(), done <-chan struct{}) {
	parentPID := parentPIDFromUPIDKey(a.opts.ParentUPID)
	if parentPID <= 0 {
		// 说不清就不假装在盯：这条回显本身就是"强杀路径没有兜底"的证据。
		_, _ = fmt.Fprintf(a.opts.ErrOut,
			"[sessiond] 子侧父存活监控：--parent-upid=%q 里取不到父 PID，**不监控**"+
				"（父被强杀时只剩 Job 与 drain/Shutdown 两条路）\n", a.opts.ParentUPID)
		closed := make(chan struct{})
		close(closed)
		return func() {}, closed
	}
	_, _ = fmt.Fprintf(a.opts.Out,
		"[sessiond] 子侧父存活监控：父 pid=%d，每 %s 复查一次（父没了就自己 drain 退出）\n",
		parentPID, subsessionParentPollInterval)

	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	var stopOnce sync.Once
	go func() {
		defer close(doneCh)
		ticker := time.NewTicker(subsessionParentPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				if storeroot.ProcessAlive(parentPID) {
					continue
				}
				_, _ = fmt.Fprintf(a.opts.ErrOut,
					"[sessiond] 父进程 pid=%d 已不在进程表里（强杀/崩溃）：子进程自我 drain 退出\n", parentPID)
				if host := a.host; host != nil {
					// 走宿主既有出口（drained → deregister），不另造一条收尾路：
					// 板上因此能收到"子会话已退出"，而不是留一条 active 的死租约。
					if err := host.Shutdown("父进程已消失（子侧父存活监控）"); err != nil {
						_, _ = fmt.Fprintf(a.opts.ErrOut, "[sessiond] 父进程消失后的 drain 报错: %v\n", err)
					}
				}
				return
			}
		}
	}()
	return func() {
		stopOnce.Do(func() { close(stopCh) })
		<-doneCh
	}, doneCh
}
