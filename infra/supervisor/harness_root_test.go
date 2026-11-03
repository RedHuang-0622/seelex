package supervisor

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ---- 数据根与用例装配 ----

// writeSession 在会话目录根下造一个会话目录（身份写在 guide.json 里，与 store 同一份读面）。
func writeSession(t *testing.T, root, project, sessionID string) string {
	t.Helper()
	dir := filepath.Join(root, project, "session-"+strings.ReplaceAll(sessionID, "/", "_"))
	if err := os.MkdirAll(filepath.Join(dir, "metadata"), 0o755); err != nil {
		t.Fatalf("建会话目录: %v", err)
	}
	now := time.Now().UTC()
	payload, err := json.Marshal(map[string]any{"session_id": sessionID, "created_at": now, "updated_at": now})
	if err != nil {
		t.Fatalf("序列化 guide.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "metadata", "guide.json"), payload, 0o644); err != nil {
		t.Fatalf("写 guide.json: %v", err)
	}
	return dir
}

// newHarness 装配一次编排（临时数据根 + 假驱动 + 真进程拉起器）。
func newHarness(t *testing.T, sessionsRoot string) (*Supervisor, *recordingDriver, *fakeLauncher, string) {
	t.Helper()
	workDir := t.TempDir()
	board := filepath.Join(workDir, "board")
	stateDir := filepath.Join(workDir, "state")
	driver := &recordingDriver{board: board}
	launcher := newFakeLauncher(t, board)
	t.Cleanup(launcher.killAll)
	instance, err := New(Options{
		Driver:           driver,
		Launcher:         launcher,
		SessionsRoot:     sessionsRoot,
		StateDir:         stateDir,
		Process:          launcher.process,
		HostReadyTimeout: 5 * time.Second,
		ShutdownTimeout:  3 * time.Second,
		PollInterval:     10 * time.Millisecond,
		Out:              testLogWriter{t},
	})
	if err != nil {
		t.Fatalf("装配编排面: %v", err)
	}
	return instance, driver, launcher, stateDir
}

// waitDead 有界等一个真进程消失。
func waitDead(t *testing.T, process *testProcess) {
	t.Helper()
	if process == nil {
		t.Fatalf("等一个不存在的进程")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !process.Alive() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("pid=%d 在 5s 内没有退出", process.PID())
}

// waitPresenceGone 有界等承载行消失（注册/注销都是跨进程事实，不能靠 sleep 猜）。
func waitPresenceGone(t *testing.T, board, sessionID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(presencePath(board, sessionID)); errors.Is(err, os.ErrNotExist) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("会话 %q 的承载行在 5s 内没有消失", sessionID)
}

// ---- 扫描用例 ----

// TestScanFindsSessionsByIdentityNotDirectoryName：开机扫描的身份只来自 guide.json。
func TestScanFindsSessionsByIdentityNotDirectoryName(t *testing.T) {
	root := t.TempDir()
	writeSession(t, root, "project-a", "s-idiomatic")
	// 一条坏目录：没有 guide.json（名字看起来像会话，但身份读不出来）。
	if err := os.MkdirAll(filepath.Join(root, "project-a", "session-broken"), 0o755); err != nil {
		t.Fatalf("建坏目录: %v", err)
	}
	scan, err := ScanSessions(root)
	if err != nil {
		t.Fatalf("ScanSessions: %v", err)
	}
	if len(scan.Sessions) != 1 || scan.Sessions[0].ID != "s-idiomatic" {
		t.Fatalf("扫描结果 = %+v，want 只出来 s-idiomatic（身份从内容读）", scan.Sessions)
	}
	if len(scan.Failures) != 1 || !strings.Contains(scan.Failures[0].Path, "session-broken") {
		t.Fatalf("坏目录没有被收集成 Failures：%+v（一条坏目录不得让整体失败）", scan.Failures)
	}
}

// TestScanAllowsAnAbsentRoot：全新安装（还没有任何会话目录）不是错误。
func TestScanAllowsAnAbsentRoot(t *testing.T) {
	scan, err := ScanSessions(filepath.Join(t.TempDir(), "nope"))
	if err != nil {
		t.Fatalf("空根: %v", err)
	}
	if len(scan.Sessions) != 0 || len(scan.Failures) != 0 {
		t.Fatalf("空根结果 = %+v，want 空", scan)
	}
}
