package sessiondapp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 数据根装配（sessiond 侧）：
//   - 启动首行回显 session storage root=<绝对路径>（与 hub 同源）；
//   - 与 hub 记录在 stateDir 的根不一致时显式拒绝并点名两个根。

func writeForeignRootMarker(t *testing.T, stateDir, storePath, writer string) {
	t.Helper()
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatalf("建 stateDir: %v", err)
	}
	raw, err := json.Marshal(map[string]any{
		"store_path":  storePath,
		"data_root":   filepath.Dir(storePath),
		"writer":      writer,
		"recorded_at": time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("编码标记: %v", err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "session-root.json"), raw, 0o600); err != nil {
		t.Fatalf("写标记: %v", err)
	}
}

func TestSessiondStartupAnnouncesSessionStorageRootFirst(t *testing.T) {
	stateDir := t.TempDir()
	storePath := filepath.Join(t.TempDir(), "sessions")
	var out bytes.Buffer
	app, err := RunSessiond(SessiondOptions{
		Version:   "test",
		SessionID: "s-root-log",
		StorePath: storePath,
		StateDir:  stateDir,
		Out:       &out,
		ErrOut:    io_DiscardWriter{},
	})
	if err != nil {
		t.Fatalf("RunSessiond: %v", err)
	}
	if app == nil {
		t.Fatal("RunSessiond 返回 nil app")
	}
	lines := strings.Split(out.String(), "\n")
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "session storage root=") {
		t.Fatalf("启动首行 = %q，want session storage root=<abs>（完整输出：\n%s）", lines[0], out.String())
	}
	if !strings.Contains(lines[0], storePath) || !filepath.IsAbs(strings.TrimPrefix(lines[0], "session storage root=")) {
		t.Fatalf("首行不是绝对数据根: %q", lines[0])
	}
}

func TestSessiondRefusesMismatchedSessionStorageRoot(t *testing.T) {
	stateDir := t.TempDir()
	storePath := filepath.Join(t.TempDir(), "sessions")
	foreign := filepath.Join(t.TempDir(), "other-sessions")
	writeForeignRootMarker(t, stateDir, foreign, "hub")

	app, err := RunSessiond(SessiondOptions{
		Version:   "test",
		SessionID: "s-root-mismatch",
		StorePath: storePath,
		StateDir:  stateDir,
		Out:       io_DiscardWriter{},
		ErrOut:    io_DiscardWriter{},
	})
	if err == nil {
		_ = app
		t.Fatal("数据根不一致时 sessiond 竟然启动成功")
	}
	for _, want := range []string{storePath, foreign, "session storage root"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("拒绝原因未点名 %q: %v", want, err)
		}
	}
}

// io_DiscardWriter 是测试用的 io.Discard 等价物（避免把 sessiond 的长期输出
// 混进测试日志）。
type io_DiscardWriter struct{}

func (io_DiscardWriter) Write(p []byte) (int, error) { return len(p), nil }
