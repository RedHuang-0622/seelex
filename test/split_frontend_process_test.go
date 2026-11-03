//go:build !gui

package test

// split_frontend_process_test.go —— W8 第一步的**进程级**判据：
// 「关掉前端不影响会话」（W7 §4 里那句当时**没成立**的话）。
//
// 摆的现场是真的：
//
//	板：`boot.RunHub`（真 store 数据根、真租约、真事件落盘、真 endpoint 文件）；
//	宿主：`dialFakeHost`（与 seelex-sessiond 走同一条协议，注册 + 回答 host.invoke，
//	      板侧的会话读面经隧道转给它执行）；
//	前端：**另一个操作系统进程**——`os.Args[0]` 自调用，走的就是 `boot.SplitAttachTUI`
//	      （`-topology=split -frontend tui` 的装配），attach 成功后挂住等父进程杀。
//
// 三条判据：
//  1. 前端进程确实起来了（它自己写下 ATTACHED + 选中的会话）；
//  2. 前端被**杀掉**之后，会话与宿主仍在板侧：新连接经 host.invoke 读得出盘上的行
//     （宿主没跟着死，读面也没塌）；
//  3. 再起一个前端进程能接回来（同一个会话，同样是真进程）。
//
// 为什么不用 `go run . -topology=split -frontend tui` 直接跑 TUI：bubbletea 要 TTY，
// 而无终端的 CI 里它只会报"不是终端"。判据要的是"**前端进程**的装配"，所以这里用
// 同一个 `SplitAttachTUI`（装配逐字相同），只省掉终端循环——省掉的恰恰是与本判据无关的那层。

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/boot"
	"github.com/RedHuang-0622/seelex/kernel/limit"
)

// splitChildEnv 标记"我是那个子进程"（不设这个变量的正常运行一律 skip）。
const splitChildEnv = "SEELEX_SPLIT_FRONTEND_CHILD"

func TestSplitFrontendExitKeepsTheSession(t *testing.T) {
	window := limit.Get().HistoryWindow
	const sessionID = "sess-split"
	total := window * 2

	stateDir := t.TempDir()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	seedStoreRows(t, dataRoot, sessionID, "split 盘上会话", total)
	pipePath := driverPipePath(t)

	hubApp, err := boot.RunHub(boot.HubOptions{
		Version: "split-frontend-process-test", Out: io.Discard,
		StateDir: stateDir, PipePath: pipePath, StorePath: storePath,
		HistoryWindow: window, BootID: "boot-split-frontend-process-test", Now: time.Now,
	})
	if err != nil {
		t.Fatalf("RunHub: %v", err)
	}
	served := make(chan error, 1)
	go func() { served <- hubApp.Serve() }()
	t.Cleanup(func() {
		if shutdownErr := hubApp.Shutdown(); shutdownErr != nil {
			t.Errorf("hub Shutdown: %v", shutdownErr)
		}
		if serveErr := <-served; serveErr != nil {
			t.Errorf("hub Serve: %v", serveErr)
		}
	})

	// 宿主：真协议、真注册（前端退出后它必须还在，这是判据 2 的另一半）。
	host := dialFakeHost(t, pipePath, stateDir)
	host.serveInvocations(hostReadInvocations(t, dataRoot, storePath))
	host.register(sessionID)

	// —— 判据 1：前端进程 #1 起来并接上会话 ——
	first := startSplitFrontendChild(t, stateDir, pipePath)
	firstSession := first.waitForAttach(t)
	if firstSession != sessionID {
		t.Fatalf("前端进程 #1 接上的会话是 %q，期望 %q", firstSession, sessionID)
	}

	// —— 判据 2：杀掉前端，会话/宿主仍在板侧 ——
	first.kill(t)
	assertBoardStillServes(t, stateDir, sessionID, window, total, "前端被 kill 之后")

	// —— 判据 3：再起一个前端进程，接得回来 ——
	second := startSplitFrontendChild(t, stateDir, pipePath)
	if secondSession := second.waitForAttach(t); secondSession != sessionID {
		t.Fatalf("前端进程 #2 接上的会话是 %q，期望 %q（接不回来就是把「前端可随时死」说反了）",
			secondSession, sessionID)
	}
	second.kill(t)
	assertBoardStillServes(t, stateDir, sessionID, window, total, "第二个前端退出之后")
}

// assertBoardStillServes 经**驱动装配**读一次快照：这条路会把读请求转给宿主
// （`session.snapshot` → host.invoke），所以"读得出盘上的行"同时证明
// 会话在、宿主在、读面在。
func assertBoardStillServes(t *testing.T, stateDir, sessionID string, window, total int, when string) {
	t.Helper()
	var frames bytes.Buffer
	model, driver, err := boot.TUIDriverModel(stateDir, &frames)
	if err != nil {
		t.Fatalf("%s，新驱动连板失败（会话/宿主应该还在）：%v\n帧日志：\n%s",
			when, err, frames.String())
	}
	_ = model
	if got := driver.SessionID(); got != sessionID {
		t.Fatalf("%s，新驱动进到会话 %q，期望 %q", when, got, sessionID)
	}
	snapshot, snapErr := driver.Snapshot(context.Background())
	if snapErr != nil {
		t.Fatalf("%s，session.snapshot 失败（宿主可能跟着前端一起没了）：%v", when, snapErr)
	}
	if len(snapshot.Conversation) != window {
		t.Fatalf("%s，快照 %d 行，期望一圈窗口 %d 行", when, len(snapshot.Conversation), window)
	}
	if last := snapshot.Conversation[len(snapshot.Conversation)-1].EventSeq; last != uint64(total) {
		t.Fatalf("%s，快照末行 seq=%d，期望 %d", when, last, total)
	}
}

// splitFrontendChild 是一个跑着的前端进程（`os.Args[0]` 自调用）。
type splitFrontendChild struct {
	cmd      *exec.Cmd
	marker   string
	stderr   string
	exitOnce bool
}

// startSplitFrontendChild 起一个**真进程**当前端：它跑 `boot.SplitAttachTUI`
// （split 入口的同一份装配），接上后写一行 ATTACHED 然后挂住等人杀。
func startSplitFrontendChild(t *testing.T, stateDir, pipePath string) *splitFrontendChild {
	t.Helper()
	dir := t.TempDir()
	child := &splitFrontendChild{
		marker: filepath.Join(dir, "child.marker"),
		stderr: filepath.Join(dir, "child.stderr"),
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestSplitFrontendChildProcess$", "-test.v")
	cmd.Env = append(os.Environ(),
		splitChildEnv+"=1",
		"SEELEX_SPLIT_CHILD_STATE="+stateDir,
		"SEELEX_SPLIT_CHILD_PIPE="+pipePath,
		"SEELEX_SPLIT_CHILD_MARKER="+child.marker,
	)
	errFile, err := os.Create(child.stderr)
	if err != nil {
		t.Fatalf("建子进程日志失败: %v", err)
	}
	cmd.Stdout = errFile
	cmd.Stderr = errFile
	if startErr := cmd.Start(); startErr != nil {
		_ = errFile.Close()
		t.Fatalf("起前端子进程失败: %v", startErr)
	}
	child.cmd = cmd
	t.Cleanup(func() { child.kill(t); _ = errFile.Close() })
	return child
}

// waitForAttach 等子进程写出 marker（不用固定 sleep 猜时间）。
func (c *splitFrontendChild) waitForAttach(t *testing.T) string {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(c.marker); err == nil {
			line := strings.TrimSpace(string(data))
			if strings.HasPrefix(line, "ATTACHED ") {
				return strings.TrimPrefix(line, "ATTACHED ")
			}
			t.Fatalf("前端子进程没有接上：%s\n子进程日志：\n%s", line, c.tail())
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("前端子进程 60s 内没有接上\n子进程日志：\n%s", c.tail())
	return ""
}

func (c *splitFrontendChild) tail() string {
	data, err := os.ReadFile(c.stderr)
	if err != nil {
		return "(读不到子进程日志)"
	}
	text := string(data)
	if len(text) > 4000 {
		text = text[len(text)-4000:]
	}
	return text
}

// kill 杀掉这个前端进程（判据要的就是"它没了"），可重复调用。
func (c *splitFrontendChild) kill(t *testing.T) {
	t.Helper()
	if c == nil || c.cmd == nil || c.cmd.Process == nil || c.exitOnce {
		return
	}
	c.exitOnce = true
	_ = c.cmd.Process.Kill()
	_ = c.cmd.Wait()
}

// TestSplitFrontendChildProcess 是子进程侧：只有带 marker 环境变量时才是前端，
// 否则 skip（这样它被 `go test ./test/` 正常扫到也不会做任何事）。
func TestSplitFrontendChildProcess(t *testing.T) {
	if os.Getenv(splitChildEnv) != "1" {
		t.Skip("不是 split 前端子进程（缺 " + splitChildEnv + "=1）")
	}
	stateDir := os.Getenv("SEELEX_SPLIT_CHILD_STATE")
	pipePath := os.Getenv("SEELEX_SPLIT_CHILD_PIPE")
	marker := os.Getenv("SEELEX_SPLIT_CHILD_MARKER")

	_, hub, err := boot.SplitAttachTUI(context.Background(), boot.SplitOptions{
		StateDir: stateDir, Out: io.Discard,
	})
	if err != nil {
		_ = os.WriteFile(marker, []byte("ERROR "+err.Error()), 0o600)
		t.Fatalf("split 前端装配失败: %v", err)
	}
	// 板子在"我们连的是哪根管道"这件事上不该有两种说法：子进程拿到的 endpoint
	// 必须就是父进程起的那块板（连错板 = 判据证据无效）。
	if pipePath != "" {
		endpoint, endpointErr := boot.ReadHubEndpoint(stateDir)
		if endpointErr != nil {
			_ = os.WriteFile(marker, []byte("ERROR 读不到 endpoint: "+endpointErr.Error()), 0o600)
			t.Fatalf("读 endpoint: %v", endpointErr)
		}
		if endpoint.Pipe != pipePath {
			_ = os.WriteFile(marker, []byte(fmt.Sprintf("ERROR 连错板: %s != %s", endpoint.Pipe, pipePath)), 0o600)
			t.Fatalf("子进程看到的板 pipe=%s，期望 %s", endpoint.Pipe, pipePath)
		}
	}
	if err := os.WriteFile(marker, []byte("ATTACHED "+hub.SessionID()), 0o600); err != nil {
		t.Fatalf("写 marker: %v", err)
	}
	// 前端进程在这里挂着：父进程要杀的就是"一个活着的驱动"。stdin 读到 EOF 也退，
	// 免得父进程意外没杀时留下僵尸。
	_, _ = io.Copy(io.Discard, os.Stdin)
}
