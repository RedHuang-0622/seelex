package hubapp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 数据根装配（hub 侧）：
//   - 启动首行回显 session storage root=<绝对路径>（与 sessiond 同源）；
//   - 与 stateDir 里 hub 记录的根不一致时显式拒绝并点名两个根。

func writeForeignSessionRootMarker(t *testing.T, stateDir, storePath, writer string) {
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

func TestHubStartupAnnouncesSessionStorageRootFirst(t *testing.T) {
	stateDir := t.TempDir()
	storePath := filepath.Join(t.TempDir(), "sessions")
	var out bytes.Buffer
	opts := testHubOptions(t, stateDir, nil)
	opts.StorePath = storePath
	opts.Out = &out
	app, err := RunHub(opts)
	if err != nil {
		t.Fatalf("RunHub: %v", err)
	}
	defer func() { _ = app.Shutdown() }()

	lines := strings.Split(out.String(), "\n")
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "session storage root=") {
		t.Fatalf("启动首行 = %q，want session storage root=<abs>（完整输出：\n%s）", lines[0], out.String())
	}
	if !strings.Contains(lines[0], storePath) || !filepath.IsAbs(strings.TrimPrefix(lines[0], "session storage root=")) {
		t.Fatalf("首行不是绝对数据根: %q", lines[0])
	}
}

func TestHubRefusesMismatchedSessionStorageRoot(t *testing.T) {
	stateDir := t.TempDir()
	storePath := filepath.Join(t.TempDir(), "sessions")
	foreign := filepath.Join(t.TempDir(), "other-sessions")
	writeForeignSessionRootMarker(t, stateDir, foreign, "hub")

	opts := testHubOptions(t, stateDir, nil)
	opts.StorePath = storePath
	app, err := RunHub(opts)
	if err == nil {
		_ = app.Shutdown()
		t.Fatal("数据根不一致时 hub 竟然启动成功")
	}
	for _, want := range []string{storePath, foreign, "session storage root"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("拒绝原因未点名 %q: %v", want, err)
		}
	}
}
