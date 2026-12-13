package test

// board_shutdown_process_test.go —— P2 的**进程级**判据：驱动一句话收掉整台机器。
//
// 判据（主文档 §1.3 的 R3/R5 与 §8.6 的级联时序）：
//   - 驱动发一次 `board.shutdown`（走 `driver/port.Residency`，也就是托盘"退出"
//     真正会调的那一格），回执 accepted 且 self 在册；
//   - 宿主先收尾退出（drain → drained → 进程退）；
//   - 板子在在册清零后**自己退出**（`--exit-when-drained`）；
//   - 全过程**没有**用到编排面的兜底强杀（本用例不调 ShutdownCascade）。
//
// 默认跳过（要构建两个二进制）：
//
//	$env:SEELEX_PROCESS_TEST=1; go test ./test/ -run 'BoardShutdown' -count=1 -v

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/boot"
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/internal/testutil"
	"github.com/RedHuang-0622/seelex/store/root"
)

func requireProcessGate(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("进程级判据在 -short 下跳过（要构建两个二进制并起子进程）")
	}
	if os.Getenv("SEELEX_PROCESS_TEST") == "" {
		t.Skip("进程级判据需显式开启：SEELEX_PROCESS_TEST=1 go test ./test/ -v")
	}
}

// TestBoardShutdownProcessDrainsHostAndExitsHub 是 P2 的真进程判据。
func TestBoardShutdownProcessDrainsHostAndExitsHub(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	requireProcessGate(t)

	repo := testutil.RepoRoot()
	workDir := t.TempDir()
	binDir := filepath.Join(workDir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("建 bin 目录: %v", err)
	}
	hubBinary := buildInfraBinary(t, binDir, "seelex-hub", "./infra/hub")
	sessiondBinary := buildInfraBinary(t, binDir, "seelex-sessiond", "./infra/sessiond")

	dataRoot := filepath.Join(workDir, "data")
	stateDir := filepath.Join(workDir, "state")
	if err := os.MkdirAll(dataRoot, 0o755); err != nil {
		t.Fatalf("建数据根: %v", err)
	}
	const sessionID = "s-board-shutdown"
	pipe := residencyPipe(t)

	supervisor, err := boot.NewSupervisor(boot.SupervisorOptions{
		StateDir:       stateDir,
		StorePath:      filepath.Join(dataRoot, "sessions"),
		PipePath:       pipe,
		HubBinary:      hubBinary,
		SessiondBinary: sessiondBinary,
		SessionID:      sessionID,
		Environment:    append(os.Environ(), "SEELEX_PLUGINS="+filepath.Join(repo, "plugins")),
		Out:            testWriter{t},
	})
	if err != nil {
		t.Fatalf("装配 supervisor: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := supervisor.EnsureHub(ctx); err != nil {
		t.Fatalf("EnsureHub: %v", err)
	}
	if err := supervisor.EnsureHost(ctx); err != nil {
		t.Fatalf("EnsureHost: %v", err)
	}
	hubPID, hostPID := supervisor.Pids()
	t.Logf("采样 ①（级联前）：hub pid=%d，会话宿主 pid=%d", hubPID, hostPID)

	driver, err := boot.DialDriver(ctx, boot.DriverDialOptions{
		StateDir: stateDir, PipePath: pipe,
		DriverID: "seelex_gui-tray-quit", Kind: "gui", BuildID: "test",
		Out: testWriter{t},
	})
	if err != nil {
		t.Fatalf("DialDriver: %v", err)
	}
	defer func() { _ = driver.Close() }()
	ports := boot.DriverPortsFromClient(driver)
	if ports.Residency == nil {
		t.Fatal("驱动端口没有 Residency：托盘退出就没有级联口（R3 无处落）")
	}

	// 等价于托盘"退出"的第一步。
	receipt, err := ports.Residency.Shutdown(ctx, port.ShutdownRequest{
		Mode: port.ShutdownDrain, Timeout: 8 * time.Second,
	})
	if err != nil {
		t.Fatalf("board.shutdown: %v", err)
	}
	if !receipt.Accepted {
		t.Fatalf("board.shutdown 没被受理：%+v", receipt)
	}
	if receipt.Mode != port.ShutdownDrain {
		t.Fatalf("回执口径 = %q，want %q", receipt.Mode, port.ShutdownDrain)
	}
	found := false
	for _, hosted := range receipt.Hosts {
		if hosted == sessionID {
			found = true
		}
	}
	if !found {
		t.Fatalf("回执的 hosts=%v 里没有 %q（板没认领这笔收尾）", receipt.Hosts, sessionID)
	}
	t.Logf("采样 ②（board.shutdown 回执）：accepted=%v hosts=%v mode=%s",
		receipt.Accepted, receipt.Hosts, receipt.Mode)
	// 前端是 hub 的最后一个本地驱动连接：frontend 先断，hub 才能最后退出。
	if err := driver.Close(); err != nil {
		t.Fatalf("前端关闭驱动连接: %v", err)
	}

	// 宿主先退、板后退——都只靠级联，不靠编排面兜底。
	waitGone(t, "会话宿主", hostPID, 20*time.Second)
	t.Logf("采样 ③：会话宿主 pid=%d 已退出", hostPID)
	waitGone(t, "hub", hubPID, 20*time.Second)
	t.Logf("采样 ④：hub pid=%d 已自退（--exit-when-drained）", hubPID)

	// 编排面这一侧也如实读到"两个都没了"（它没被要求强杀任何进程）。
	if root.ProcessAlive(hostPID) || root.ProcessAlive(hubPID) {
		t.Fatalf("级联之后仍有进程存活：host=%v hub=%v",
			root.ProcessAlive(hostPID), root.ProcessAlive(hubPID))
	}
}

// waitGone 有界地等一个 pid 消失（内核判活，不看进程表里有没有这一行）。
func waitGone(t *testing.T, name string, pid int, budget time.Duration) {
	t.Helper()
	deadline := time.Now().Add(budget)
	for time.Now().Before(deadline) {
		if !root.ProcessAlive(pid) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s pid=%d 在 %s 内没有消失（级联没有收干净）", name, pid, budget)
}
