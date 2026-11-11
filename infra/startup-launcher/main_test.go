package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/internal/launcher"
)

const startupProbeEnv = "SEELEX_STARTUP_LAUNCHER_PROBE"

func TestMain(m *testing.M) {
	if path := os.Getenv(startupProbeEnv); path != "" {
		payload, _ := json.Marshal(struct {
			Args []string `json:"args"`
			Dir  string   `json:"dir"`
		}{Args: os.Args[1:], Dir: mustGetwd()})
		_ = os.WriteFile(path, payload, 0o600)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func mustGetwd() string {
	dir, err := os.Getwd()
	if err != nil {
		return "cwd-error: " + err.Error()
	}
	return dir
}

// TestStartUsesGuidevRootAndSplitArgs 启动测试二进制作为替身目标，验证真实进程
// 层确实带上了 split 参数，并把工作目录设成启动器所在目录。
func TestStartUsesGuidevRootAndSplitArgs(t *testing.T) {
	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(binDir, launcher.ChoiceGUI+launcher.ExeSuffix())
	data, err := os.ReadFile(helper)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, data, 0o755); err != nil {
		t.Fatal(err)
	}

	probe := filepath.Join(root, "probe.json")
	t.Setenv(startupProbeEnv, probe)
	spec := launcher.StartupSpec{
		Target: target,
		Dir:    root,
		Args:   []string{"-topology=split", "--probe"},
	}
	if err := launcher.Start(spec, nil, nil, nil); err != nil {
		t.Fatalf("Start: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(probe); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("子进程没有写出启动探针")
		}
		time.Sleep(20 * time.Millisecond)
	}

	raw, err := os.ReadFile(probe)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Args []string `json:"args"`
		Dir  string   `json:"dir"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Dir != root {
		t.Errorf("child cwd = %q, want %q", got.Dir, root)
	}
	if len(got.Args) != 2 || got.Args[0] != "-topology=split" || got.Args[1] != "--probe" {
		t.Errorf("child args = %#v", got.Args)
	}
}
