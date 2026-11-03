package test

// sessiond_idle_process_test.go —— D27 的**进程级反向判据**（空闲休眠：不主动退出）。
//
// 判据分四段，缺一段都不算完成：
//
//	① 空闲超过阈值 → 宿主自己打出"已释放会话驻留"（休眠真的发生了）；
//	② 那一刻**进程仍在**（pid 可探活）——"空闲到点就消失"这条路不存在；
//	③ 那一刻**连接与在册表仍在**：`board.state.hosts[]` 还是同一个 pid、同一个 idle；
//	④ 下一次投递能把它叫醒并**正常跑完一回合**，跑完进程仍然在（没被唤醒后顺手自退）。
//
// 另外两条负向证据：宿主自己的 stdout 里不许出现 drain / deregister（它没有走关机路径），
// 也不许出现第二次"已释放会话驻留"（一次空闲窗口只休眠一次）。
//
// 默认跳过（要构建两个二进制并起子进程）：
//
//	$env:SEELEX_PROCESS_TEST=1; go test ./test/ -run TestSessiondIdleSuspend -count=1 -v

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store/root"
)

// idleSuspendThreshold 是本用例的休眠阈值：短到能在一次跑测里看见，长到不会在装配期误触发。
const idleSuspendThreshold = "2s"

// waitForSessiondLog 等某句日志出现（有界；判据里不用固定 sleep 猜时间）。
func waitForSessiondLog(t *testing.T, process *sessiondProcess, contains string, timeout time.Duration) []string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if matched := process.lines(t, contains); len(matched) > 0 {
			return matched
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil
}

// boardHostEntry 读 `board.state` 里这个会话的承载行（谁在承载、什么阶段）。
func boardHostEntry(t *testing.T, driver *testDriver, sessionID string) (contracthub.HostEntry, bool) {
	t.Helper()
	reply, err := driver.call(contracthub.MethodBoardState, map[string]any{})
	if err != nil {
		t.Fatalf("board.state 失败: %v", err)
	}
	var state struct {
		Hosts []contracthub.HostEntry `json:"hosts"`
	}
	if err := reply.DecodeResult(&state); err != nil {
		t.Fatalf("解析 board.state 回执失败: %v", err)
	}
	for _, entry := range state.Hosts {
		if entry.SessionID == sessionID {
			return entry, true
		}
	}
	return contracthub.HostEntry{}, false
}

// TestSessiondIdleSuspendKeepsHostAndWakesOnDeliver 是 D27 的进程级判据。
func TestSessiondIdleSuspendKeepsHostAndWakesOnDeliver(t *testing.T) {
	requireProcessGate(t)

	binDir := t.TempDir()
	hubBin := buildInfraBinary(t, binDir, "seelex-hub", "./infra/hub")
	sessiondBin := buildInfraBinary(t, binDir, "seelex-sessiond", "./infra/sessiond")

	dataRoot := filepath.Join(t.TempDir(), "data")
	for _, dir := range []string{filepath.Join(dataRoot, "sessions"), filepath.Join(dataRoot, "state")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("建数据根失败: %v", err)
		}
	}
	pipe := residencyPipe(t)

	hubLog, err := os.Create(filepath.Join(dataRoot, "hub.log"))
	if err != nil {
		t.Fatalf("建 hub 日志失败: %v", err)
	}
	hubCmd := exec.Command(hubBin,
		"--store-path", filepath.Join(dataRoot, "sessions"),
		"--state-dir", filepath.Join(dataRoot, "state"),
		"--pipe-path", pipe)
	hubCmd.Dir = dataRoot
	hubCmd.Stdout = hubLog
	hubCmd.Stderr = hubLog
	if err := hubCmd.Start(); err != nil {
		t.Fatalf("起 hub 失败: %v", err)
	}
	t.Cleanup(func() {
		_ = hubCmd.Process.Kill()
		_, _ = hubCmd.Process.Wait()
		_ = hubLog.Close()
	})
	if !waitForFile(t, filepath.Join(dataRoot, "state", "hub.endpoint.json"), 30*time.Second) {
		data, _ := os.ReadFile(filepath.Join(dataRoot, "hub.log"))
		t.Fatalf("hub 没有发布 endpoint；日志:\n%s", tail(string(data), 2000))
	}

	const sessionID = "s-idle-suspend"
	process := startSessiond(t, sessiondBin, dataRoot, pipe, sessionID, "--idle-suspend="+idleSuspendThreshold)
	pid := process.cmd.Process.Pid
	if pid <= 0 {
		t.Fatalf("宿主 pid 读数不合理：%d", pid)
	}
	if policies := waitForSessiondLog(t, process, "空闲休眠：阈值", 10*time.Second); len(policies) == 0 {
		t.Fatalf("宿主没有回显休眠策略（说明 --idle-suspend 没被读懂或没接线）")
	} else {
		t.Logf("采样 ① 休眠策略：%s", strings.TrimSpace(policies[0]))
	}

	driver := dialTestDriver(t, pipe, filepath.Join(dataRoot, "state"), "driver-idle")
	driver.registerObserver("obs-idle")

	// —— 先跑一回合：这样进程里"有驻留"可释放（否则休眠只会如实报"没有驻留"）。——
	deliverTurn(t, driver, sessionID, "msg-idle-1", "你好")
	kinds, _ := driver.collectEvents(90*time.Second, func(kinds []string) bool {
		return len(kinds) > 0 && contracthub.IsTerminalTurnEvent(kinds[len(kinds)-1])
	})
	if len(kinds) == 0 {
		t.Fatalf("第一回合没有任何事件（宿主可能已经不在）")
	}
	t.Logf("采样 ② 第一回合事件：%v", kinds)

	// —— ① 空闲到阈值：休眠真的发生了。——
	released := waitForSessiondLog(t, process, "空闲休眠：已释放会话驻留", 45*time.Second)
	if len(released) == 0 {
		stdout, _ := os.ReadFile(process.stdoutPath)
		stderr, _ := os.ReadFile(process.stdoutPath + ".err")
		t.Fatalf("空闲超过 %s 没有休眠。stdout 末段:\n%s\nstderr:\n%s",
			idleSuspendThreshold, tail(string(stdout), 2000), tail(string(stderr), 2000))
	}
	t.Logf("采样 ③ 休眠：%s", strings.TrimSpace(released[0]))

	// —— ② 进程仍在。——
	if !root.ProcessAlive(pid) {
		t.Fatalf("空闲休眠后宿主 pid=%d 不在了：这是 self-exit，D27 红", pid)
	}

	// —— ③ 连接与在册表仍在：还是同一个 pid、还是 idle。——
	//
	// 板上的 `phase` 是**心跳快照**（心跳间隔 10s，`HeartbeatInterval`），所以刚跑完回合
	// 那会儿板上还写着 busy。等下一次心跳把 idle 送上来即可——这一等本身就是证据：
	// 心跳还在续租，说明连接与租约都没有因为休眠而失效。
	entry, hosted := boardHostEntry(t, driver, sessionID)
	if !hosted {
		t.Fatalf("休眠后板上没有 %q 的承载行：在册表失效了（休眠不许摘在册）", sessionID)
	}
	if entry.PID != pid {
		t.Fatalf("休眠后承载 pid 从 %d 变成 %d：这不是休眠，是换了一任宿主", pid, entry.PID)
	}
	phaseDeadline := time.Now().Add(30 * time.Second)
	for entry.Phase != contracthub.HostPhaseIdle {
		if time.Now().After(phaseDeadline) {
			t.Fatalf("休眠后 30s 内板上 phase 仍为 %q（want idle）：心跳或连接可能断了", entry.Phase)
		}
		time.Sleep(500 * time.Millisecond)
		current, stillHosted := boardHostEntry(t, driver, sessionID)
		if !stillHosted || current.PID != pid {
			t.Fatalf("等心跳期间承载行变了（hosted=%v pid=%d，want %d）：在册表不稳定", stillHosted, current.PID, pid)
		}
		entry = current
	}
	t.Logf("采样 ④ 板面：hosts[%s] pid=%d phase=%s（心跳仍在续，连接与在册表都还在）", sessionID, entry.PID, entry.Phase)

	// —— 负向证据之一：一次空闲窗口只休眠一次（上面等心跳的十几秒里若判据重复触发，
	// 这里就会数出好几行）。——
	if repeated := process.lines(t, "空闲休眠：已释放会话驻留"); len(repeated) != 1 {
		t.Fatalf("同一段空闲窗口里休眠了 %d 次（want 1）：判据不是「每个检查周期都睡」", len(repeated))
	}

	// —— ④ 一次投递就能叫醒，并正常跑完一回合。——
	deliverTurn(t, driver, sessionID, "msg-idle-2", "醒一醒")
	wokenKinds, _ := driver.collectEvents(90*time.Second, func(kinds []string) bool {
		return len(kinds) > 0 && contracthub.IsTerminalTurnEvent(kinds[len(kinds)-1])
	})
	if len(wokenKinds) == 0 {
		t.Fatalf("休眠后投递没有叫醒宿主（没有任何事件）")
	}
	if !contracthub.IsTerminalTurnEvent(wokenKinds[len(wokenKinds)-1]) {
		t.Fatalf("唤醒后的回合没有终止事件：%v", wokenKinds)
	}
	if !root.ProcessAlive(pid) {
		t.Fatalf("唤醒并跑完一回合后宿主 pid=%d 不在了：跑完回合就自退，D27 红", pid)
	}
	t.Logf("采样 ⑤ 唤醒回合事件：%v（pid=%d 仍在）", wokenKinds, pid)

	// —— 负向证据之二：它没有走关机路径。——
	stdout, _ := os.ReadFile(process.stdoutPath)
	for _, forbidden := range []string{"host.drain", "deregister", "drained"} {
		if strings.Contains(string(stdout), forbidden) {
			t.Fatalf("宿主 stdout 里出现 %q：休眠路径不许产生关机信号（D27）", forbidden)
		}
	}
}
