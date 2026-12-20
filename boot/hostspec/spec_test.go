package hostspec

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSpecWorkerPluginRoundTripAndLegacy 钉住 worker_plugin 增量字段：
// 新 spec 读回生效插件；旧 spec 缺该字段读为空（由 sessiond 按 default 解析）。
func TestSpecWorkerPluginRoundTripAndLegacy(t *testing.T) {
	dir := t.TempDir()
	newPath := filepath.Join(dir, "new.json")
	if err := os.WriteFile(newPath, []byte(`{
	  "role_name": "backend-coding",
	  "plugins": ["software-engineering"],
	  "worker_plugin": "software-engineering",
	  "execution": {"surface": "hub", "session_id": "w-new"}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	spec, hash, err := LoadSpec(newPath)
	if err != nil {
		t.Fatalf("LoadSpec(new): %v", err)
	}
	if hash == "" || spec.WorkerPlugin != "software-engineering" {
		t.Fatalf("worker_plugin 未读回：hash=%q spec=%+v", hash, spec)
	}
	if _, statErr := os.Stat(newPath); !os.IsNotExist(statErr) {
		t.Fatalf("spec 读完必须删除：%v", statErr)
	}

	legacyPath := filepath.Join(dir, "legacy.json")
	if err := os.WriteFile(legacyPath, []byte(`{
	  "role_name": "backend-coding",
	  "plugins": ["software-engineering"],
	  "execution": {"surface": "hub", "session_id": "w-old"}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	legacy, _, err := LoadSpec(legacyPath)
	if err != nil {
		t.Fatalf("LoadSpec(legacy): %v", err)
	}
	if legacy.WorkerPlugin != "" {
		t.Fatalf("旧 spec 缺 worker_plugin 应读为空：%q", legacy.WorkerPlugin)
	}
}
