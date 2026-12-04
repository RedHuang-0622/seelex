package test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/boot"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/internal/testutil"
	"github.com/RedHuang-0622/seelex/store/root"
)

// residency_lifecycle_test.go —— P1 的**进程级**判据：前端离开，会话不受影响。
//
// 判据（主文档 §1.3）：
//   - R2：前端（驱动）断了以后，承载会话的 sessiond **pid 不变**；
//   - R5 的前半段：断开唯一驱动后 hub pid 也不变，`board.state` 仍可查；
//   - 级联：`Supervisor.ShutdownCascade` 走完之后两类进程都不在了。
//
// 为什么要在真进程上测：同进程内"关掉前端"只是关掉一个对象，量不出"进程还在不在"。
// 默认跳过（要构建两个二进制）：
//
//	$env:SEELEX_PROCESS_TEST=1; go test ./test/ -run 'TestResidencyLifecycle' -count=1 -v
//
// 与 R1 的关系（**如实记录**）：本用例证明的是"驱动（前端）死掉不影响会话"这条
// 不变量，在**驱动形态**下成立；GUI 本体仍是 mono（引擎在 GUI 进程里），
// 所以 `kill seelex_gui.exe` 仍会带走它自己的会话——缺的是 bridge 的端口迁移。

// residencyPipe 造一根本用例独占的管道名（不与其他用例/真实安装抢）。
func residencyPipe(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return `\\.\pipe\seelex-residency-` + t.Name() + "-" + filepath.Base(t.TempDir())
	}
	return filepath.Join(t.TempDir(), "hub.sock")
}

// TestResidencyLifecycleSessionSurvivesDriverDeath 是 P1 的主判据。
func TestResidencyLifecycleSessionSurvivesDriverDeath(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	requireProcessGate(t)

	repo := testutil.RepoRoot()
	workDir := t.TempDir()
	binDir := filepath.Join(workDir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("建 bin 目录: %v", err)
	}
	// 复用同包既有的构建助手（sessiond_process_test.go）：一份"怎么构建 infra 二进制"
	// 的写法，不各写一遍。
	hubBinary := buildInfraBinary(t, binDir, "seelex-hub", "./infra/hub")
	sessiondBinary := buildInfraBinary(t, binDir, "seelex-sessiond", "./infra/sessiond")

	dataRoot := filepath.Join(workDir, "data")
	stateDir := filepath.Join(workDir, "state")
	if err := os.MkdirAll(dataRoot, 0o755); err != nil {
		t.Fatalf("建数据根: %v", err)
	}
	storePath := filepath.Join(dataRoot, "sessions")
	pipe := residencyPipe(t)
	const sessionID = "s-residency-lifecycle"

	supervisor, err := boot.NewSupervisor(boot.SupervisorOptions{
		StateDir:       stateDir,
		StorePath:      storePath,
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
	if !supervisor.HubOwned() {
		t.Fatalf("本用例应拉起自己的板子（HubOwned=false 说明复用了别人的实例）")
	}
	if err := supervisor.EnsureHost(ctx); err != nil {
		t.Fatalf("EnsureHost: %v", err)
	}
	hubPID, hostPID := supervisor.Pids()
	if hubPID <= 0 || hostPID <= 0 {
		t.Fatalf("读到的 pid 不合理：hub=%d host=%d", hubPID, hostPID)
	}
	t.Logf("采样 ①（split 起）：hub pid=%d，会话宿主 pid=%d", hubPID, hostPID)

	hosted, ok, err := supervisor.HostPresence(ctx, sessionID)
	if err != nil {
		t.Fatalf("board.state: %v", err)
	}
	if !ok {
		t.Fatalf("板上没有 %q 的承载行（host.register 没成功？）", sessionID)
	}
	if hosted.PID != hostPID {
		t.Fatalf("hosts[].pid=%d want sessiond pid=%d（谁在承载这个会话）", hosted.PID, hostPID)
	}

	// —— 前端（驱动）起来、读到东西、然后"死掉" ——
	driver, err := boot.DialDriver(ctx, boot.DriverDialOptions{
		StateDir: stateDir, PipePath: pipe,
		DriverID: "seelex_gui-residency", Kind: "gui", BuildID: "test",
		Out: testWriter{t},
	})
	if err != nil {
		t.Fatalf("DialDriver: %v", err)
	}
	ports := boot.DriverPortsFromClient(driver)
	// 关键端口缺一格 = 前端不能用（D7 的关键面）：必须红。
	if missing := ports.Critical(); len(missing) > 0 {
		t.Fatalf("驱动关键端口没交齐（缺一格 = 前端不能用）：%v", missing)
	}
	// 边缘端口缺失只该让对应面板退场，不许当关键失败：只记一行，不红。
	if missing := ports.Optional(); len(missing) > 0 {
		t.Logf("边缘端口未装配（对应面板退场，其余照常）：%v", missing)
	}
	if _, listErr := ports.Catalog.ListSessions(ctx); listErr != nil {
		t.Fatalf("前端读会话列表失败: %v", listErr)
	}
	if err := driver.Close(); err != nil {
		t.Fatalf("前端关闭连接: %v", err)
	}
	t.Logf("采样 ②（kill 前端 after Close）：驱动连接已断")

	// R2：前端没了，承载会话的进程必须还在——这就是"前端可随时死"的字面意思。
	if !root.ProcessAlive(hostPID) {
		t.Fatalf("前端断开后会话宿主 pid=%d 不在了：关前端把会话带走了（R2 红）", hostPID)
	}
	if !root.ProcessAlive(hubPID) {
		t.Fatalf("前端断开后 hub pid=%d 不在了：板常驻不成立（R5 红）", hubPID)
	}
	// 重开一个前端（"重开 GUI"）：必须还能看到同一个会话、同一任承载。
	secondDriver, err := boot.DialDriver(ctx, boot.DriverDialOptions{
		StateDir: stateDir, PipePath: pipe,
		DriverID: "seelex_gui-residency-2", Kind: "gui", BuildID: "test",
		Out: testWriter{t},
	})
	if err != nil {
		t.Fatalf("重开前端失败: %v", err)
	}
	defer func() { _ = secondDriver.Close() }()
	sessions, err := boot.DriverPortsFromClient(secondDriver).Catalog.ListSessions(ctx)
	if err != nil {
		t.Fatalf("重开前端后读会话列表: %v", err)
	}
	found := false
	for _, session := range sessions {
		if session.SessionID == sessionID {
			found = true
		}
	}
	if !found {
		t.Fatalf("重开前端后看不到会话 %q（板上会话丢了）：%+v", sessionID, sessions)
	}
	again, ok, err := supervisor.HostPresence(ctx, sessionID)
	if err != nil || !ok {
		t.Fatalf("重开前端后 board.state 查不到承载行（err=%v ok=%v）", err, ok)
	}
	if again.PID != hostPID {
		t.Fatalf("重开前端后承载 pid 从 %d 变成 %d：会话被重开了（不是 resume）", hostPID, again.PID)
	}
	t.Logf("采样 ② 复核：会话 pid 仍为 %d，hub pid 仍为 %d", again.PID, hubPID)
	if err := secondDriver.Close(); err != nil {
		t.Fatalf("关闭最后一个测试驱动连接: %v", err)
	}

	// —— 级联收尾：走完之后两类进程都不该还在 ——
	if err := supervisor.ShutdownCascade(ctx, boot.ShutdownDrain, boot.DefaultCascadeTimeout); err != nil {
		t.Fatalf("ShutdownCascade: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if !root.ProcessAlive(hostPID) && !root.ProcessAlive(hubPID) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if root.ProcessAlive(hostPID) {
		t.Fatalf("级联之后会话宿主 pid=%d 还在", hostPID)
	}
	if root.ProcessAlive(hubPID) {
		t.Fatalf("级联之后 hub pid=%d 还在", hubPID)
	}
	t.Logf("采样 ③（级联收尾后）：hub pid=%d 与会话宿主 pid=%d 都已消失", hubPID, hostPID)
}

// testWriter 把编排面的读数转进测试日志（判据要能看到"它自己说了什么"）。
type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Logf("%s", string(p))
	return len(p), nil
}
